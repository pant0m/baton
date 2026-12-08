package service_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"baton/server/internal/config"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestWave3BIMSecretsUseWorkspaceDEKAndRotateCleanly(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	jwtSecret := []byte("wave3b-test-master-secret-32bytes!")
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	agents := service.NewAgentService(f.pool, q, clock)
	agents.SetMasterKey(jwtSecret)
	agent, err := agents.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name:    new("IM Rotation Agent"),
		EnvVars: map[string]*string{"AGENT_API_KEY": new("sk-wave3b-test")},
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	sec := service.NewSecurityService(f.pool, q, clock)
	sec.SetMasterKey(jwtSecret)
	im := service.NewIMChannelService(f.pool, q, nil, config.Config{
		JWTSecret: jwtSecret,
		Env:       "development",
	}, clock, nil)
	defer im.Close()

	// 1. Save a Slack channel via service (encrypted with workspace DEK v1).
	botToken := "xoxb-wave3b-secret-token"
	signingSecret := "wave3b-signing-secret"
	ch, err := im.UpsertChannel(ctx, f.ws, agent.ID, f.owner, service.RoleOwner, "slack", service.UpsertIMChannelInput{
		BotToken:      &botToken,
		SigningSecret: &signingSecret,
	})
	if err != nil {
		t.Fatalf("UpsertChannel: %v", err)
	}

	rawBefore, err := q.GetAgentMessagingChannel(ctx, db.GetAgentMessagingChannelParams{WorkspaceID: f.ws, ID: ch.ID})
	if err != nil {
		t.Fatalf("GetAgentMessagingChannel: %v", err)
	}
	if !strings.HasPrefix(rawBefore.BotTokenEnc, "dek:v1:") || !strings.HasPrefix(rawBefore.SigningSecretEnc, "dek:v1:") {
		t.Fatalf("expected dek:v1 envelope on IM secrets, got bot=%q sig=%q", rawBefore.BotTokenEnc, rawBefore.SigningSecretEnc)
	}

	// 2. Seed a legacy static-key message_issue_draft (pre-upgrade format) to verify seamless rotation.
	legacyWebhook := "https://hooks.example.test/reply/legacy-token"
	legacyEnc, err := service.EncryptWeixinToken(jwtSecret, legacyWebhook)
	if err != nil {
		t.Fatalf("EncryptWeixinToken legacy: %v", err)
	}
	draftRow, err := q.InsertMessageIssueDraft(ctx, db.InsertMessageIssueDraftParams{
		WorkspaceID:       f.ws,
		UserID:            f.owner,
		ChannelID:         ch.ID,
		Provider:          "slack",
		ExternalThreadKey: "thread-1",
		ReplyContextEnc:   legacyEnc,
		Title:             "Rotate me",
		Description:       "",
		CreatedAt:         now,
		ExpiresAt:         now.Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("InsertMessageIssueDraft: %v", err)
	}

	// 3. Rotate workspace DEK (v1 -> v2) and verify agent env vars, IM channel secrets, and draft secret all re-encrypt.
	rot, err := sec.RotateDEK(ctx, f.ws, service.RoleOwner)
	if err != nil {
		t.Fatalf("RotateDEK: %v", err)
	}
	if rot.ActiveKeyVersion != 2 {
		t.Fatalf("ActiveKeyVersion = %d, want 2", rot.ActiveKeyVersion)
	}
	if rot.ReencryptedCount < 4 {
		t.Fatalf("ReencryptedCount = %d, want >= 4 (agent env, bot_token, signing_secret, draft reply_context)", rot.ReencryptedCount)
	}

	rawAfter, err := q.GetAgentMessagingChannel(ctx, db.GetAgentMessagingChannelParams{WorkspaceID: f.ws, ID: ch.ID})
	if err != nil {
		t.Fatalf("GetAgentMessagingChannel after rotate: %v", err)
	}
	if !strings.HasPrefix(rawAfter.BotTokenEnc, "dek:v2:") || !strings.HasPrefix(rawAfter.SigningSecretEnc, "dek:v2:") {
		t.Fatalf("expected dek:v2 envelope after rotation, got bot=%q sig=%q", rawAfter.BotTokenEnc, rawAfter.SigningSecretEnc)
	}
	if rawAfter.BotTokenEnc == rawBefore.BotTokenEnc || rawAfter.SigningSecretEnc == rawBefore.SigningSecretEnc {
		t.Fatalf("IM ciphertexts did not change on DEK rotation")
	}
	draftAfter, err := q.GetMessageIssueDraft(ctx, db.GetMessageIssueDraftParams{WorkspaceID: f.ws, UserID: f.owner, ID: draftRow.ID})
	if err != nil {
		t.Fatalf("GetMessageIssueDraft after rotate: %v", err)
	}
	if !strings.HasPrefix(draftAfter.ReplyContextEnc, "dek:v2:") {
		t.Fatalf("legacy draft secret not upgraded to dek:v2: %q", draftAfter.ReplyContextEnc)
	}

	// 4. Inbound Slack signature verification still decrypts the rotated v2 signing secret cleanly.
	ts := "1714557600"
	body := []byte(`{"type":"url_verification","challenge":"ok-after-rotate"}`)
	mac := hmac.New(sha256.New, []byte(signingSecret))
	mac.Write([]byte("v0:" + ts + ":" + string(body)))
	sig := "v0=" + hex.EncodeToString(mac.Sum(nil))
	now = time.Unix(1714557600, 0).UTC()
	headers := make(http.Header)
	headers.Set("X-Slack-Request-Timestamp", ts)
	headers.Set("X-Slack-Signature", sig)
	resp, err := im.HandleInbound(ctx, service.IMInboundRequest{
		Method:   http.MethodPost,
		Provider: "slack",
		Token:    rawAfter.WebhookToken,
		Headers:  headers,
		RawBody:  body,
	})
	if err != nil {
		t.Fatalf("HandleInbound after DEK rotation: %v", err)
	}
	if resp.Challenge == nil || *resp.Challenge != "ok-after-rotate" {
		t.Fatalf("HandleInbound challenge = %v, want ok-after-rotate", resp.Challenge)
	}
}

func TestWave3BChiefProjectWritesFencedAfterRunCancelled(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()

	issue := f.createRunIssue(t, "todo")
	runID := f.seedRun(t, issue.ID)
	bundle := f.mustClaim(t, runID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatalf("AuthenticateRunToken: %v", err)
	}
	principal.IsChiefOfStaff = true
	principal.OriginUserID = f.owner
	principal.OriginUserRole = service.RoleOwner
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, runID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "cancelled",
	}); err != nil {
		t.Fatalf("cancel run: %v", err)
	}

	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	existing, err := projects.Create(service.WithViewer(service.WithMemberActor(ctx, f.owner), f.owner, service.RoleOwner), f.ws, f.owner, service.ProjectInput{Name: new("Live Project")})
	if err != nil {
		t.Fatalf("seed project: %v", err)
	}

	cancelledChiefCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	if _, err := projects.Create(cancelledChiefCtx, f.ws, f.owner, service.ProjectInput{Name: new("Ghost Project")}); !errors.Is(err, service.ErrRunTokenRevoked) {
		t.Fatalf("Project.Create under cancelled Chief run = %v, want ErrRunTokenRevoked", err)
	}
	if _, err := projects.Update(cancelledChiefCtx, f.ws, existing.ID, f.owner, service.RoleOwner, service.ProjectInput{Name: new("Renamed by Ghost")}); !errors.Is(err, service.ErrRunTokenRevoked) {
		t.Fatalf("Project.Update under cancelled Chief run = %v, want ErrRunTokenRevoked", err)
	}
	if _, err := projects.Archive(cancelledChiefCtx, f.ws, existing.ID, f.owner, service.RoleOwner); !errors.Is(err, service.ErrRunTokenRevoked) {
		t.Fatalf("Project.Archive under cancelled Chief run = %v, want ErrRunTokenRevoked", err)
	}
}

func TestWave3BRobfigCronSemanticsAndValidation(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 3, 2, 8, 50, 0, 0, time.UTC) // Monday
	cases := []struct {
		expr string
		tz   string
		want string
	}{
		{"*/15 9-17 * * 1-5", "UTC", "2026-03-02T09:00:00Z"},
		{"0 9 * * 0", "UTC", "2026-03-08T09:00:00Z"},
		{"0 9 * * 7", "UTC", "2026-03-08T09:00:00Z"},
		{"0 9 * * 5-7", "UTC", "2026-03-06T09:00:00Z"},
		{"0 9 * * 1-7/2", "UTC", "2026-03-02T09:00:00Z"},
		{"30 9 15 * 1", "UTC", "2026-03-02T09:30:00Z"},
		{"0 9 * * *", "Asia/Shanghai", "2026-03-03T09:00:00+08:00"},
	}
	for _, tc := range cases {
		res := service.PreviewCron(tc.expr, tc.tz, base, 1)
		if !res.Valid || len(res.NextRuns) != 1 || res.NextRuns[0] != tc.want {
			t.Fatalf("PreviewCron(%q, %q) = %+v, want [%s]", tc.expr, tc.tz, res, tc.want)
		}
	}
	for _, bad := range []string{"", "@daily", "0 0 * * * *", "60 * * * *", "0 0 30 2 *", "TZ=UTC 0 9 * * *", "0 9 * * 7-2", "0 9 * * 8", "0 9 * * 7/0"} {
		if res := service.PreviewCron(bad, "UTC", base, 1); res.Valid {
			t.Fatalf("PreviewCron(%q) unexpectedly succeeded: %+v", bad, res)
		}
	}
}
