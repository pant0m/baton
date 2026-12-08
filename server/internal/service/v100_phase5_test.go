package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/agent"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestV100Phase5DashboardPricingAndRuntimeMetrics(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	clock := func() time.Time { return now }

	runtimes := service.NewRuntimeService(f.pool, f.q, clock)
	agents := service.NewAgentService(f.pool, f.q, clock)
	runs := service.NewRunService(f.pool, f.q, clock)
	statuses := service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, clock, statuses, &service.IssueDeleteHooks{RunService: runs})
	projects := service.NewProjectService(f.pool, f.q, clock, nil)
	usage := service.NewUsageService(f.pool, f.q, clock)
	dashboard := service.NewDashboardService(f.pool, f.q, clock)

	// Register a machine with 2 runtimes so scope=runtime vs scope=machine can be verified.
	kinds := agent.EngineKinds()
	reg, err := runtimes.Register(t.Context(), f.ws, f.owner, service.RegisterRuntimesInput{
		MachineID:    "phase5-machine-01",
		MachineName:  "Phase 5 Host",
		BootID:       uuid.New(),
		DaemonSecret: "phase5-daemon-secret-1234",
		Runtimes: []service.RegisterRuntimeInput{
			{CLIKind: kinds[0]},
			{CLIKind: kinds[1]},
		},
	})
	if err != nil || len(reg.Runtimes) != 2 {
		t.Fatalf("register runtimes = %+v, %v", reg, err)
	}
	rtA, rtB := reg.Runtimes[0], reg.Runtimes[1]

	agentAlpha, err := agents.Create(t.Context(), f.ws, f.owner, service.AgentInput{
		Name:      new("Alpha Builder"),
		RuntimeID: new(pgconv.UUID(rtA.ID)),
	})
	if err != nil {
		t.Fatalf("create agent alpha: %v", err)
	}
	agentBeta, err := agents.Create(t.Context(), f.ws, f.owner, service.AgentInput{
		Name:      new("Beta Verifier"),
		RuntimeID: new(pgconv.UUID(rtB.ID)),
	})
	if err != nil {
		t.Fatalf("create agent beta: %v", err)
	}

	ownerCtx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	pubProj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{Name: new("Public Analytics")})
	if err != nil {
		t.Fatal(err)
	}
	privProj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Confidential R&D"),
		Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatal(err)
	}

	executeIssueRun := func(projID uuid.UUID, agID uuid.UUID, rt service.Runtime, provider, model string, inTok, outTok int64, rawCost float64, dur time.Duration, outcome, failCode string) {
		t.Helper()
		iss, err := issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
			Title:       new("Phase 5 Run Task"),
			ProjectID:   new(pgconv.UUID(projID)),
			SetAssignee: true,
			Assignee:    &service.Actor{Type: service.ActorAgent, ID: agID},
		})
		if err != nil {
			t.Fatalf("create issue for run: %v", err)
		}
		bundle, err := runs.Claim(t.Context(), f.ws, f.owner, protocol.ClaimRequest{
			RuntimeID:  rt.ID,
			Generation: rt.Generation,
		})
		if err != nil || bundle == nil || bundle.Issue.ID != iss.ID {
			t.Fatalf("claim run = %+v, %v", bundle, err)
		}
		if _, err := runs.StartRun(t.Context(), f.ws, f.owner, bundle.Run.ID, protocol.StartRunRequest{
			RuntimeID:  rt.ID,
			Generation: rt.Generation,
		}); err != nil {
			t.Fatalf("start run: %v", err)
		}
		if err := runs.ReportUsage(t.Context(), f.ws, f.owner, bundle.Run.ID, protocol.UsageReportRequest{
			RuntimeID:  rt.ID,
			Generation: rt.Generation,
			Usage: []protocol.UsageSnapshot{{
				Provider:     provider,
				Model:        model,
				InputTokens:  inTok,
				OutputTokens: outTok,
				TotalTokens:  inTok + outTok,
				CostUSD:      &rawCost,
			}},
		}); err != nil {
			t.Fatalf("report usage: %v", err)
		}
		now = now.Add(dur)
		failKind := ""
		if outcome == "failed" {
			failKind = "permanent"
		}
		if _, err := runs.FinishRun(t.Context(), f.ws, f.owner, bundle.Run.ID, protocol.FinishRunRequest{
			RuntimeID:   rt.ID,
			Generation:  rt.Generation,
			Outcome:     outcome,
			FailureKind: failKind,
			FailureCode: failCode,
		}); err != nil {
			t.Fatalf("finish run: %v", err)
		}
	}

	// Day 1: Alpha completes 2 runs on public project; Beta fails 1 run with quota_exceeded on public project.
	executeIssueRun(pubProj.ID, agentAlpha.ID, rtA, "vendor-alpha", "llm-sonnet-pro", 100_000, 50_000, 0.25, 2*time.Second, "completed", "")
	executeIssueRun(pubProj.ID, agentAlpha.ID, rtA, "vendor-alpha", "llm-sonnet-pro", 200_000, 100_000, 0.50, 4*time.Second, "completed", "")
	now = now.Add(24 * time.Hour)
	// Day 2: Beta fails with quota_exceeded (should also auto-record '5h' rate-limit window on rtB!) and verification_failed on private project.
	executeIssueRun(pubProj.ID, agentBeta.ID, rtB, "vendor-beta", "llm-fast", 50_000, 10_000, 0.10, 1*time.Second, "failed", "quota_exceeded")
	executeIssueRun(privProj.ID, agentBeta.ID, rtB, "vendor-beta", "llm-fast", 40_000, 10_000, 0.08, 1*time.Second, "failed", "verification_failed")

	// Verify auto-recorded 5h rate-limit window on rtB, and scope=runtime vs scope=machine metrics!
	metricsB, err := runtimes.GetMetrics(ownerCtx, f.ws, rtB.ID, 7, "runtime")
	if err != nil {
		t.Fatalf("get runtime B metrics: %v", err)
	}
	if len(metricsB.Daily) != 7 || len(metricsB.RateLimits) != 1 || metricsB.RateLimits[0].WindowKind != "5h" || metricsB.RateLimits[0].UtilizationPct != 100 {
		t.Fatalf("expected auto-recorded 5h rate limit on rtB, got %+v", metricsB)
	}
	var sumRuntimeRuns int64
	for _, d := range metricsB.Daily {
		sumRuntimeRuns += d.RunCount
	}
	if sumRuntimeRuns != 2 {
		t.Fatalf("scope=runtime run count = %d, want 2", sumRuntimeRuns)
	}

	metricsMachine, err := runtimes.GetMetrics(ownerCtx, f.ws, rtA.ID, 7, "machine")
	if err != nil {
		t.Fatalf("get machine metrics: %v", err)
	}
	var sumMachineRuns int64
	for _, d := range metricsMachine.Daily {
		sumMachineRuns += d.RunCount
	}
	if sumMachineRuns != 4 || len(metricsMachine.RateLimits) != 1 {
		t.Fatalf("scope=machine run count = %d (want 4), rate_limits = %+v", sumMachineRuns, metricsMachine.RateLimits)
	}

	// Custom pricing override math: override vendor-alpha / llm-sonnet-pro ($10/1M input, $20/1M output).
	// Total vendor-alpha tokens = 300k input ($3.00) + 150k output ($3.00) = $6.00 (replacing $0.75 raw cost!).
	pricing, err := usage.UpsertModelPricing(ownerCtx, f.ws, f.owner, service.UpsertModelPricingInput{
		Provider:    "vendor-alpha",
		Model:       "llm-sonnet-pro",
		InputPer1M:  10.0,
		OutputPer1M: 20.0,
	})
	if err != nil {
		t.Fatalf("upsert model pricing: %v", err)
	}

	dashOwner, err := dashboard.Summary(ownerCtx, f.ws, "7d", nil)
	if err != nil {
		t.Fatalf("dashboard summary owner: %v", err)
	}
	// Owner sees all 4 runs: $6.00 (Alpha override) + $0.10 + $0.08 (Beta fallback) = $6.18.
	if dashOwner.Totals.RunCount != 4 || dashOwner.Totals.CompletedRuns != 2 || dashOwner.Totals.FailedRuns != 2 ||
		math.Abs(dashOwner.Totals.SuccessRatePct-50.0) > 1e-6 || math.Abs(dashOwner.Totals.CostUSD-6.18) > 1e-6 {
		t.Fatalf("unexpected owner dashboard totals: %+v", dashOwner.Totals)
	}
	if len(dashOwner.Daily) != 7 || len(dashOwner.Leaderboard) != 2 || dashOwner.Leaderboard[0].AgentID != agentAlpha.ID || dashOwner.Leaderboard[0].AvgDurationMS != 3000 {
		t.Fatalf("unexpected leaderboard or daily buckets: leaderboard=%+v", dashOwner.Leaderboard)
	}
	if len(dashOwner.ErrorsByCategory) != 2 || len(dashOwner.ErrorsByAgent) != 1 || dashOwner.ErrorsByAgent[0].AgentID != agentBeta.ID {
		t.Fatalf("unexpected error attribution: by_cat=%+v by_agent=%+v", dashOwner.ErrorsByCategory, dashOwner.ErrorsByAgent)
	}
	if got := service.CategorizeRunFailure("transient", "run failed (upstream request rate or concurrency limit reached)"); got != "quota_exceeded" {
		t.Fatalf("CategorizeRunFailure(rate_limited) = %q, want quota_exceeded", got)
	}

	// Verify UsageService.Summary also applies the same custom pricing override!
	usageSum, err := usage.Summary(ownerCtx, f.ws, f.owner, "7d", "issue")
	if err != nil || usageSum.Totals.CostUSD == nil || math.Abs(*usageSum.Totals.CostUSD-6.18) > 1e-6 {
		t.Fatalf("usage summary override cost = %v, err = %v (want 6.18)", usageSum.Totals.CostUSD, err)
	}

	// Non-owner outsider viewer cannot access private project in dashboard (filtered from workspace summary, 404 on explicit project_id).
	outsider := addPhase3Member(t, f, "phase5-outsider@example.com", service.RoleMember)
	outsiderCtx := service.WithViewer(service.WithMemberActor(t.Context(), outsider), outsider, service.RoleMember)
	dashOutsider, err := dashboard.Summary(outsiderCtx, f.ws, "7d", nil)
	if err != nil {
		t.Fatal(err)
	}
	if dashOutsider.Totals.RunCount != 3 || math.Abs(dashOutsider.Totals.CostUSD-6.10) > 1e-6 {
		t.Fatalf("outsider dashboard leaked private project run: %+v", dashOutsider.Totals)
	}
	if _, err := dashboard.Summary(outsiderCtx, f.ws, "7d", &privProj.ID); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("outsider dashboard for private project = %v, want ErrProjectNotFound", err)
	}

	// Delete model pricing override and verify fallback to raw run_usage.cost_usd ($0.75 + $0.10 + $0.08 = $0.93).
	if err := usage.DeleteModelPricing(ownerCtx, f.ws, pricing.ID); err != nil {
		t.Fatal(err)
	}
	dashFallback, err := dashboard.Summary(ownerCtx, f.ws, "7d", nil)
	if err != nil || math.Abs(dashFallback.Totals.CostUSD-0.93) > 1e-6 {
		t.Fatalf("dashboard fallback cost = %v, %v (want 0.93)", dashFallback.Totals.CostUSD, err)
	}
}

func TestV100Phase5EnvelopeCryptoRotationAndLogRedaction(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	clock := func() time.Time { return now }
	masterSecret := []byte("phase5-master-jwt-secret-key-material")

	workspaces := service.NewWorkspaceService(f.pool, f.q, clock)
	vaultWS, err := workspaces.Create(t.Context(), f.owner, service.CreateWorkspaceInput{
		Name: "Vault Crypto Workspace",
		Slug: "vault-crypto-ws",
	})
	if err != nil {
		t.Fatalf("create vault workspace: %v", err)
	}
	runtimes := service.NewRuntimeService(f.pool, f.q, clock)
	reg, err := runtimes.Register(t.Context(), vaultWS.ID, f.owner, runtimeInput())
	if err != nil {
		t.Fatalf("register vault runtime: %v", err)
	}
	vaultClaim := protocol.ClaimRequest{RuntimeID: reg.Runtimes[0].ID, Generation: reg.Runtimes[0].Generation}

	agents := service.NewAgentService(f.pool, f.q, clock)
	agents.SetMasterKey(masterSecret)
	runs := service.NewRunService(f.pool, f.q, clock)
	runs.SetMasterKey(masterSecret)
	chats := service.NewChatService(f.pool, f.q, clock, runs)
	chats.SetMasterKey(masterSecret)
	security := service.NewSecurityService(f.pool, f.q, clock)
	security.SetMasterKey(masterSecret)
	statuses := service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, clock, statuses, &service.IssueDeleteHooks{RunService: runs})

	secretValue := "super-secret-vault-cred-987654"
	ag, err := agents.Create(t.Context(), vaultWS.ID, f.owner, service.AgentInput{
		Name:      new("Vault Agent"),
		RuntimeID: new(pgconv.UUID(vaultClaim.RuntimeID)),
		EnvVars: map[string]*string{
			"VAULT_TOKEN_KEY": &secretValue,
		},
	})
	if err != nil {
		t.Fatalf("create vault agent: %v", err)
	}

	// 1. Verify raw DB column `agents.env_vars` does NOT contain plaintext secret!
	var rawEnvText string
	if err := f.pool.QueryRow(t.Context(), `SELECT env_vars::text FROM agents WHERE id = $1`, ag.ID).Scan(&rawEnvText); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rawEnvText, secretValue) || !strings.Contains(rawEnvText, service.SecretPlaceholderV1) {
		t.Fatalf("agents.env_vars leaked plaintext or missed placeholder: %s", rawEnvText)
	}

	beforeSecrets, err := f.q.ListAgentSecrets(t.Context(), db.ListAgentSecretsParams{WorkspaceID: vaultWS.ID, AgentID: ag.ID})
	if err != nil || len(beforeSecrets) != 1 || beforeSecrets[0].KeyVersion != 1 || strings.Contains(beforeSecrets[0].Ciphertext, secretValue) {
		t.Fatalf("unexpected agent_secrets before rotation: %+v, %v", beforeSecrets, err)
	}

	// 2. Role checks on GetEncryptionStatus & RotateDEK + live online rotation to key_version 2!
	if _, err := security.GetEncryptionStatus(t.Context(), vaultWS.ID, service.RoleMember); !errors.Is(err, service.ErrSecurityForbidden) {
		t.Fatalf("member GetEncryptionStatus = %v, want ErrSecurityForbidden", err)
	}
	statusAdmin, err := security.GetEncryptionStatus(t.Context(), vaultWS.ID, service.RoleAdmin)
	if err != nil || statusAdmin.ActiveKeyVersion != 1 || statusAdmin.EncryptedSecretCount != 1 {
		t.Fatalf("admin GetEncryptionStatus = %+v, %v", statusAdmin, err)
	}
	if _, err := security.RotateDEK(t.Context(), vaultWS.ID, service.RoleAdmin); !errors.Is(err, service.ErrSecurityOwnerRequired) {
		t.Fatalf("admin RotateDEK = %v, want ErrSecurityOwnerRequired", err)
	}

	now = now.Add(time.Minute)
	rotated, err := security.RotateDEK(t.Context(), vaultWS.ID, service.RoleOwner)
	if err != nil {
		t.Fatalf("owner RotateDEK: %v", err)
	}
	if rotated.ActiveKeyVersion != 2 || rotated.RetiredKeyCount != 1 || rotated.ReencryptedCount < 1 {
		t.Fatalf("unexpected rotation result: %+v", rotated)
	}

	afterSecrets, err := f.q.ListAgentSecrets(t.Context(), db.ListAgentSecretsParams{WorkspaceID: vaultWS.ID, AgentID: ag.ID})
	if err != nil || len(afterSecrets) != 1 || afterSecrets[0].KeyVersion != 2 ||
		afterSecrets[0].Nonce == beforeSecrets[0].Nonce || afterSecrets[0].Ciphertext == beforeSecrets[0].Ciphertext {
		t.Fatalf("secret was not re-encrypted with fresh nonce on key_version 2: before=%+v after=%+v", beforeSecrets, afterSecrets)
	}

	// 3. Verify Claim decrypts seamlessly under rotated key_version 2, then test Owner vs Non-Owner redaction!
	ownerCtx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	iss, err := issues.Create(ownerCtx, vaultWS.ID, f.actor, service.IssueInput{
		Title:       new("Secret Execution Check"),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: ag.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := runs.Claim(t.Context(), vaultWS.ID, f.owner, vaultClaim)
	if err != nil || bundle == nil || bundle.Issue.ID != iss.ID {
		t.Fatalf("claim after rotation = %+v, %v", bundle, err)
	}
	if got := bundle.Agent.EnvVars["VAULT_TOKEN_KEY"]; got != secretValue {
		t.Fatalf("decrypted env var after rotation = %q, want %q", got, secretValue)
	}

	if _, err := runs.StartRun(t.Context(), vaultWS.ID, f.owner, bundle.Run.ID, protocol.StartRunRequest{
		RuntimeID: vaultClaim.RuntimeID, Generation: vaultClaim.Generation,
	}); err != nil {
		t.Fatal(err)
	}
	msgPayload := fmt.Sprintf(`{"type":"block","text":"Loaded credential %s for deployment"}`, secretValue)
	toolPayload := `{"callId":"call_1","name":"deploy","args":{"api_key":"inline-vendor-key-111","cmd":"curl -H 'Authorization: Bearer tok_live_abcdef12345' --key sk-live998877665544"}}`
	if _, err := runs.IngestEvents(t.Context(), vaultWS.ID, f.owner, bundle.Run.ID, protocol.EventsBatchRequest{
		RuntimeID:  vaultClaim.RuntimeID,
		Generation: vaultClaim.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "message", Payload: json.RawMessage(msgPayload), CreatedAt: now},
			{Seq: 2, Kind: "tool_start", Payload: json.RawMessage(toolPayload), CreatedAt: now},
			{Seq: 3, Kind: "message", Payload: json.RawMessage(fmt.Sprintf(`{"type":"delta","delta":"%s"}`, secretValue[:10])), CreatedAt: now},
			{Seq: 4, Kind: "message", Payload: json.RawMessage(fmt.Sprintf(`{"type":"delta","delta":"%s"}`, secretValue[10:])), CreatedAt: now},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Owner receives unredacted events.
	ownerEvents, err := runs.ListEvents(ownerCtx, vaultWS.ID, bundle.Run.ID, 0, 50)
	if err != nil || !strings.Contains(string(ownerEvents.Events[0].Payload), secretValue) ||
		!strings.Contains(string(ownerEvents.Events[1].Payload), "inline-vendor-key-111") {
		t.Fatalf("owner should see unredacted events, got %+v", ownerEvents)
	}

	// Non-owner member (and admin) receives redacted events & exports!
	memberUser, err := f.q.CreateUser(t.Context(), db.CreateUserParams{Email: "phase5-log-viewer@example.com", Name: "Log Viewer"})
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, f.pool, vaultWS.ID, memberUser.ID, service.RoleMember)
	memberID := memberUser.ID
	memberCtx := service.WithViewer(service.WithMemberActor(t.Context(), memberID), memberID, service.RoleMember)
	memberEvents, err := runs.ListEvents(memberCtx, vaultWS.ID, bundle.Run.ID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	ev0, ev1 := string(memberEvents.Events[0].Payload), string(memberEvents.Events[1].Payload)
	if strings.Contains(ev0, secretValue) || !strings.Contains(ev0, "[REDACTED_SECRET]") {
		t.Fatalf("non-owner message event failed secret redaction: %s", ev0)
	}
	for _, leaked := range []string{"inline-vendor-key-111", "tok_live_abcdef12345", "sk-live998877665544"} {
		if strings.Contains(ev1, leaked) {
			t.Fatalf("non-owner tool event leaked %q: %s", leaked, ev1)
		}
	}
	if !strings.Contains(ev1, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in tool event: %s", ev1)
	}

	exportedHTML, err := runs.ExportRun(memberCtx, vaultWS.ID, bundle.Run.ID, "html", "")
	if err != nil {
		t.Fatal(err)
	}
	htmlStr := string(exportedHTML.Body)
	for _, leaked := range []string{secretValue, "inline-vendor-key-111", "tok_live_abcdef12345", "sk-live998877665544"} {
		if strings.Contains(htmlStr, leaked) {
			t.Fatalf("non-owner HTML export leaked %q", leaked)
		}
	}

	// Also verify ChatService.ListRunEvents redacts for non-owner on shared chat!
	sharedChat, err := chats.Create(ownerCtx, vaultWS.ID, f.owner, service.CreateChatInput{
		AgentID:    ag.ID,
		Title:      "Shared Ops Chat",
		Visibility: service.ChatVisibilityWorkspace,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runs.FinishRun(t.Context(), vaultWS.ID, f.owner, bundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID: vaultClaim.RuntimeID, Generation: vaultClaim.Generation, Outcome: "completed",
	}); err != nil {
		t.Fatal(err)
	}
	sent, err := chats.SendMessage(ownerCtx, vaultWS.ID, f.owner, sharedChat.ID, service.SendChatMessageInput{Body: "Check vault"})
	if err != nil {
		t.Fatal(err)
	}
	chatBundle, err := runs.Claim(t.Context(), vaultWS.ID, f.owner, vaultClaim)
	if err != nil || chatBundle == nil || chatBundle.Run.ID != sent.Run.ID {
		t.Fatalf("claim chat run = %+v, %v", chatBundle, err)
	}
	if _, err := runs.IngestEvents(t.Context(), vaultWS.ID, f.owner, chatBundle.Run.ID, protocol.EventsBatchRequest{
		RuntimeID:  vaultClaim.RuntimeID,
		Generation: vaultClaim.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "message", Payload: json.RawMessage(msgPayload), CreatedAt: now},
		},
	}); err != nil {
		t.Fatal(err)
	}
	chatPage, err := chats.ListRunEvents(memberCtx, vaultWS.ID, memberID, sharedChat.ID, chatBundle.Run.ID, 0, 50)
	if err != nil || strings.Contains(string(chatPage.Events[0].Payload), secretValue) || !strings.Contains(string(chatPage.Events[0].Payload), "[REDACTED_SECRET]") {
		t.Fatalf("ChatService.ListRunEvents failed non-owner redaction: %+v, %v", chatPage, err)
	}
}

func TestV100Phase5PrivateProjectsAndMultiUseInvites(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	clock := func() time.Time { return now }

	statuses := service.NewStatusService(f.pool, f.q, clock, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, clock, statuses, &service.IssueDeleteHooks{RunService: f.runs})
	comments := service.NewCommentService(f.pool, f.q, clock, service.CommentHooks{})
	comments.Runs = f.runs
	chats := service.NewChatService(f.pool, f.q, clock, f.runs)
	inbox := service.NewInboxService(f.pool, f.q, clock)
	docs := service.NewDocService(f.pool, f.q, chats, inbox, clock)
	projects := service.NewProjectService(f.pool, f.q, clock, nil)
	search := service.NewSearchService(f.pool, f.q)
	workspaces := service.NewWorkspaceService(f.pool, f.q, clock)

	creatorID := addPhase3Member(t, f, "priv-creator@example.com", service.RoleMember)
	teammateID := addPhase3Member(t, f, "priv-teammate@example.com", service.RoleMember)
	outsiderID := addPhase3Member(t, f, "priv-outsider@example.com", service.RoleMember)

	ownerCtx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	creatorCtx := service.WithViewer(service.WithMemberActor(t.Context(), creatorID), creatorID, service.RoleMember)
	teammateCtx := service.WithViewer(service.WithMemberActor(t.Context(), teammateID), teammateID, service.RoleMember)
	outsiderCtx := service.WithViewer(service.WithMemberActor(t.Context(), outsiderID), outsiderID, service.RoleMember)

	privProj, err := projects.Create(creatorCtx, f.ws, creatorID, service.ProjectInput{
		Name:        new("Project Stealth"),
		Description: new("StealthQuantumToken secret initiative"),
		Visibility:  new(service.ProjectVisibilityPrivate),
	})
	if err != nil || privProj.Visibility != service.ProjectVisibilityPrivate || privProj.MemberCount != 1 {
		t.Fatalf("create private project = %+v, %v", privProj, err)
	}

	creatorActor := service.Actor{Type: service.ActorMember, ID: creatorID}
	privIssue, err := issues.Create(creatorCtx, f.ws, creatorActor, service.IssueInput{
		Title:       new("StealthQuantumToken Core Task"),
		Description: new("Confidential kernel work"),
		ProjectID:   new(pgconv.UUID(privProj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := comments.Create(creatorCtx, f.ws, privIssue.Identifier, creatorActor, service.CreateCommentInput{
		Body: "StealthQuantumToken comment body",
	}); err != nil {
		t.Fatal(err)
	}
	privDoc, err := docs.Create(creatorCtx, f.ws, creatorActor, service.CreateDocInput{
		Title:     "StealthQuantumToken Spec",
		Content:   "Confidential architecture doc",
		ProjectID: &privProj.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Outsider cannot see project, issue, doc, or search hits!
	if list, _, err := projects.List(outsiderCtx, f.ws); err != nil || len(list) != 0 {
		t.Fatalf("outsider projects list = %+v, %v", list, err)
	}
	if _, err := projects.Get(outsiderCtx, f.ws, privProj.ID); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("outsider projects.Get = %v", err)
	}
	if list, _, err := issues.List(outsiderCtx, f.ws, service.IssueListInput{}); err != nil || len(list) != 0 {
		t.Fatalf("outsider issues list = %+v, %v", list, err)
	}
	if _, err := issues.Get(outsiderCtx, f.ws, privIssue.Identifier); !errors.Is(err, service.ErrIssueNotFound) {
		t.Fatalf("outsider issues.Get = %v", err)
	}
	if list, err := docs.List(outsiderCtx, f.ws, service.ListDocsInput{}); err != nil || len(list) != 0 {
		t.Fatalf("outsider docs list = %+v, %v", list, err)
	}
	if _, err := docs.Get(outsiderCtx, f.ws, privDoc.ID); !errors.Is(err, service.ErrDocNotFound) {
		t.Fatalf("outsider docs.Get = %v", err)
	}
	if res, err := search.Search(outsiderCtx, f.ws, outsiderID, service.SearchInput{Query: "StealthQuantumToken"}); err != nil || len(res.Results) != 0 {
		t.Fatalf("outsider search leaked private items: %+v, %v", res, err)
	}

	// Document access requires project membership even for the workspace owner.
	if res, err := search.Search(ownerCtx, f.ws, f.owner, service.SearchInput{Query: "StealthQuantumToken"}); err != nil || len(res.Results) != 3 {
		t.Fatalf("owner search expected 3 matches (project, issue, comment), got %d (%+v), err=%v", len(res.Results), res.Results, err)
	}

	// Creator adds teammate -> teammate gains access to all 4 surfaces; removing teammate revokes access.
	if _, err := projects.AddMember(creatorCtx, f.ws, privProj.ID, creatorID, service.RoleMember, service.AddProjectMemberInput{
		UserID: teammateID,
		Role:   service.ProjectRoleMember,
	}); err != nil {
		t.Fatalf("creator add teammate: %v", err)
	}
	if res, err := search.Search(teammateCtx, f.ws, teammateID, service.SearchInput{Query: "StealthQuantumToken"}); err != nil || len(res.Results) != 4 {
		t.Fatalf("teammate search expected 4 matches, got %d (%+v), err=%v", len(res.Results), res.Results, err)
	}
	if _, err := projects.AddMember(teammateCtx, f.ws, privProj.ID, teammateID, service.RoleMember, service.AddProjectMemberInput{
		UserID: outsiderID,
	}); !errors.Is(err, service.ErrProjectForbidden) {
		t.Fatalf("non-lead teammate AddMember = %v, want ErrProjectForbidden", err)
	}
	if err := projects.RemoveMember(creatorCtx, f.ws, privProj.ID, teammateID, creatorID, service.RoleMember); err != nil {
		t.Fatalf("remove teammate: %v", err)
	}
	if _, err := projects.Get(teammateCtx, f.ws, privProj.ID); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("removed teammate projects.Get = %v", err)
	}

	// Multi-use invites: max_uses = 5 and max_uses = 0 (unlimited).
	fiveRow, fiveToken, err := workspaces.CreateInvite(ownerCtx, f.ws, f.owner, service.CreateWorkspaceInviteInput{
		Role:    service.RoleMember,
		MaxUses: new(5),
	})
	if err != nil || !fiveRow.MaxUses.Valid || fiveRow.MaxUses.Int32 != 5 || fiveRow.UseCount != 0 {
		t.Fatalf("create 5-use invite = %+v, %v", fiveRow, err)
	}
	for i := 1; i <= 5; i++ {
		u, uErr := f.q.CreateUser(t.Context(), db.CreateUserParams{
			Email: fmt.Sprintf("five-use-%d@example.com", i),
			Name:  fmt.Sprintf("Five User %d", i),
		})
		if uErr != nil {
			t.Fatal(uErr)
		}
		if _, _, aErr := workspaces.AcceptInvite(t.Context(), fiveToken, u); aErr != nil {
			t.Fatalf("accept #%d failed: %v", i, aErr)
		}
		pub, gErr := workspaces.GetInvite(t.Context(), fiveToken)
		if gErr != nil {
			t.Fatal(gErr)
		}
		wantStatus := "pending"
		if i == 5 {
			wantStatus = "accepted"
		}
		if pub.UseCount != int32(i) || pub.Status != wantStatus {
			t.Fatalf("after accept #%d: pub = %+v, want count=%d status=%s", i, pub, i, wantStatus)
		}
	}
	sixthUser, err := f.q.CreateUser(t.Context(), db.CreateUserParams{Email: "five-use-6@example.com", Name: "Sixth"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := workspaces.AcceptInvite(t.Context(), fiveToken, sixthUser); !errors.Is(err, service.ErrInviteUnavailable) {
		t.Fatalf("6th accept on 5-use invite = %v, want ErrInviteUnavailable", err)
	}

	unlimRow, unlimToken, err := workspaces.CreateInvite(ownerCtx, f.ws, f.owner, service.CreateWorkspaceInviteInput{
		Role:    service.RoleMember,
		MaxUses: new(0),
	})
	if err != nil || unlimRow.MaxUses.Valid {
		t.Fatalf("create unlimited invite = %+v, %v", unlimRow, err)
	}
	for i := 1; i <= 3; i++ {
		u, _ := f.q.CreateUser(t.Context(), db.CreateUserParams{
			Email: fmt.Sprintf("unlim-%d@example.com", i),
			Name:  fmt.Sprintf("Unlimited %d", i),
		})
		if _, _, err := workspaces.AcceptInvite(t.Context(), unlimToken, u); err != nil {
			t.Fatalf("unlimited accept #%d: %v", i, err)
		}
	}
	pubUnlim, err := workspaces.GetInvite(t.Context(), unlimToken)
	if err != nil || pubUnlim.MaxUses != nil || pubUnlim.UseCount != 3 || pubUnlim.Status != "pending" {
		t.Fatalf("unlimited invite after 3 uses = %+v, %v", pubUnlim, err)
	}
	_ = testutil.NewDB
}
