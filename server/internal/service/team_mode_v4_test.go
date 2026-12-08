package service_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestTeamModeInviteAcceptanceAndSignup(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	now := statusClock()
	clock := func() time.Time { return now }
	workspaces := service.NewWorkspaceService(f.pool, q, clock)
	account := service.NewAccountService(f.pool, q, config.Config{DevVerificationCode: "888888"}, clock, nil)
	publisher := &testutil.RecordingPublisher{}
	workspaces.SetPublisher(publisher)

	invite, plain, err := workspaces.CreateInvite(ctx, f.ws, f.owner, service.CreateWorkspaceInviteInput{
		Email: "Invitee@EXAMPLE.com", Role: service.RoleAdmin,
	})
	if err != nil || len(plain) != len("bati_")+40 || !strings.HasPrefix(plain, "bati_") || invite.TokenPrefix != plain[:12] {
		t.Fatalf("create email invite = %+v, %v", invite, err)
	}
	stored, err := q.GetWorkspaceInviteByTokenHash(ctx, auth.HashAccessToken(plain))
	if err != nil || stored.ID != invite.ID || stored.Email != "invitee@example.com" || !stored.ExpiresAt.Equal(now.Add(7*24*time.Hour)) {
		t.Fatalf("stored invitation = %+v, %v", stored, err)
	}
	if _, err := account.SendCode(ctx, "uninvited@example.com", "zh-CN"); !errors.Is(err, service.ErrSignupNotAllowed) {
		t.Fatalf("signup without invite = %v", err)
	}
	invitee, fresh := verifyCode(t, account, "INVITEE@example.com", sendCode(t, account, "invitee@example.com"))
	if !fresh {
		t.Fatal("email invite did not permit signup")
	}
	owner, err := q.GetUserByID(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := workspaces.AcceptInvite(ctx, plain, owner); !errors.Is(err, service.ErrInviteEmailMismatch) {
		t.Fatalf("accept email invite with different email = %v", err)
	}
	invitee.Email = strings.ToUpper(invitee.Email)
	ws, member, err := workspaces.AcceptInvite(ctx, plain, invitee)
	if err != nil || ws.ID != f.ws || member.Role != service.RoleAdmin || member.UserID != invitee.ID {
		t.Fatalf("accepted membership = %+v, %v", member, err)
	}
	if _, _, err := workspaces.AcceptInvite(ctx, plain, invitee); !errors.Is(err, service.ErrInviteUnavailable) {
		t.Fatalf("accepted invite replay = %v", err)
	}
	events := publisher.Drain()
	if len(events) != 4 || events[0].Type != service.EventInviteChanged || events[1].Type != service.EventMemberChanged || events[2].Type != service.EventInviteChanged ||
		events[3].Type != service.EventPersonalInvitesChanged || events[3].UserID == nil || *events[3].UserID != invitee.ID {
		t.Fatalf("invite events = %+v", events)
	}

	_, link, err := workspaces.CreateInvite(ctx, f.ws, invitee.ID, service.CreateWorkspaceInviteInput{Role: service.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	linkUser, err := q.CreateUser(ctx, db.CreateUserParams{Email: "link-user@example.com", Name: "Link User"})
	if err != nil {
		t.Fatal(err)
	}
	if _, member, err := workspaces.AcceptInvite(ctx, link, linkUser); err != nil || member.Role != service.RoleMember {
		t.Fatalf("accept link without a designated email = %+v, %v", member, err)
	}
	_, existingMemberLink, err := workspaces.CreateInvite(ctx, f.ws, invitee.ID, service.CreateWorkspaceInviteInput{Role: service.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	if _, member, err := workspaces.AcceptInvite(ctx, existingMemberLink, owner); err != nil || member.Role != service.RoleOwner {
		t.Fatalf("link changed the existing owner role: %+v, %v", member, err)
	}

	expiring, expiringToken, err := workspaces.CreateInvite(ctx, f.ws, f.owner, service.CreateWorkspaceInviteInput{
		Email: "expires@example.com", Role: service.RoleMember, ExpiresInDays: new(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	now = expiring.ExpiresAt.Add(-time.Minute)
	code := sendCode(t, account, expiring.Email)
	now = expiring.ExpiresAt
	if _, err := account.SendCode(ctx, expiring.Email, "zh-CN"); !errors.Is(err, service.ErrSignupNotAllowed) {
		t.Fatalf("signup for expired invite = %v", err)
	}
	if _, _, err := account.VerifyCode(ctx, expiring.Email, code); !errors.Is(err, service.ErrInvalidCode) {
		t.Fatalf("verify for expired invite = %v", err)
	}
	if _, _, err := workspaces.AcceptInvite(ctx, expiringToken, invitee); !errors.Is(err, service.ErrInviteUnavailable) {
		t.Fatalf("accept expired invite = %v", err)
	}
	if view, err := workspaces.GetInvite(ctx, expiringToken); err != nil || view.Status != "expired" {
		t.Fatalf("expired invite = %+v, %v", view, err)
	}

	revoked, revokedToken, err := workspaces.CreateInvite(ctx, f.ws, f.owner, service.CreateWorkspaceInviteInput{Email: "revoked@example.com", Role: service.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	code = sendCode(t, account, revoked.Email)
	if err := workspaces.RevokeInvite(ctx, f.ws, f.owner, revoked.ID); err != nil {
		t.Fatal(err)
	}
	if view, err := workspaces.GetInvite(ctx, revokedToken); err != nil || view.Status != "revoked" {
		t.Fatalf("revoked invite = %+v, %v", view, err)
	}
	if _, _, err := account.VerifyCode(ctx, revoked.Email, code); !errors.Is(err, service.ErrInvalidCode) {
		t.Fatalf("verify after revoke = %v", err)
	}

	oauth, _, err := workspaces.CreateInvite(ctx, f.ws, f.owner, service.CreateWorkspaceInviteInput{Email: "oauth@example.com", Role: service.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	if user, err := account.CompleteOAuthLogin(ctx, "oidc", "oauth-invitee", oauth.Email, "OAuth Invitee"); err != nil || user.Email != oauth.Email {
		t.Fatalf("invited OAuth signup = %+v, %v", user, err)
	}
	if _, err := account.CompleteOAuthLogin(ctx, "oidc", "uninvited", expiring.Email, "Uninvited"); !errors.Is(err, service.ErrSignupNotAllowed) {
		t.Fatalf("expired OAuth signup = %v", err)
	}
}

func TestTeamModeConcurrentOwnerDemotions(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	workspaces := service.NewWorkspaceService(f.pool, q, statusClock)
	admin := createWorkspaceUser(t, q, "co-owner@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, admin, service.RoleAdmin)

	if _, err := workspaces.UpdateMemberRole(ctx, f.ws, admin, admin, service.RoleOwner); !errors.Is(err, service.ErrMemberForbidden) {
		t.Fatalf("admin promotion to owner = %v", err)
	}
	if err := workspaces.RemoveMember(ctx, f.ws, admin, f.owner); !errors.Is(err, service.ErrMemberForbidden) {
		t.Fatalf("admin removal of owner = %v", err)
	}
	if err := workspaces.RemoveMember(ctx, f.ws, f.owner, f.owner); !errors.Is(err, service.ErrLastOwner) {
		t.Fatalf("last owner removal = %v", err)
	}
	if _, err := workspaces.UpdateMemberRole(ctx, f.ws, f.owner, admin, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, id := range []uuid.UUID{f.owner, admin} {
		go func() {
			<-start
			_, err := workspaces.UpdateMemberRole(ctx, f.ws, id, id, service.RoleMember)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, service.ErrLastOwner)) || (second == nil && errors.Is(first, service.ErrLastOwner))) {
		t.Fatalf("concurrent owner demotions = %v and %v", first, second)
	}
}

func TestTeamModeSharedChatSessionAndRunAudience(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	peer := createWorkspaceUser(t, f.q, "chat-peer@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, peer, service.RoleMember)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	publisher := &testutil.RecordingPublisher{}
	chats.SetPublisher(publisher)
	f.runs.SetPublisher(publisher)
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent, Visibility: service.ChatVisibilityWorkspace})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chats.Get(ctx, f.ws, uuid.New(), chat.ID, service.ChatGetInput{}); !errors.Is(err, service.ErrChatNotFound) {
		t.Fatalf("nonmember shared chat access = %v", err)
	}
	if _, err := chats.Update(ctx, f.ws, peer, chat.ID, service.UpdateChatInput{AutoMode: new(true)}); err != nil {
		t.Fatal(err)
	}
	first, err := chats.SendMessage(ctx, f.ws, peer, chat.ID, service.SendChatMessageInput{Body: "Shared turn from a teammate"})
	if err != nil || first.Message.AuthorID != peer {
		t.Fatalf("shared send = %+v, %v", first, err)
	}
	bundle := f.claimCollaborationRun(t)
	if bundle.Run.ID != first.Run.ID || bundle.Chat.Visibility != service.ChatVisibilityWorkspace || !bundle.Chat.AutoMode {
		t.Fatalf("shared bundle settings = %+v", bundle.Chat)
	}
	f.startSteerable(t, bundle.Run.ID)
	steered, err := chats.SendMessage(ctx, f.ws, peer, chat.ID, service.SendChatMessageInput{Body: "Steer the shared reply", BusyAction: "steer"})
	if err != nil || steered.RunInput == nil {
		t.Fatalf("shared steer = %+v, %v", steered, err)
	}
	if _, err := f.runs.AckRunInput(ctx, f.ws, f.owner, bundle.Run.ID, steered.RunInput.ID, protocol.AckRunInputRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Status: "delivered",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.UpdateSession(ctx, f.ws, f.owner, bundle.Run.ID, protocol.SessionUpdateRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, SessionID: "shared-session",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, bundle.Run.ID, protocol.EventsBatchRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"shared text"}`), CreatedAt: statusClock()},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Outcome: "completed", FinalText: "shared response",
	}); err != nil {
		t.Fatal(err)
	}
	session, err := f.q.GetAgentChatSession(ctx, db.GetAgentChatSessionParams{
		WorkspaceID: f.ws, ChatID: chat.ID, RuntimeID: f.claim.RuntimeID, AgentID: f.agent,
	})
	if err != nil || session.SessionID != "shared-session" {
		t.Fatalf("session saved under chat owner = %+v, %v", session, err)
	}
	if _, err := chats.SendMessage(ctx, f.ws, peer, chat.ID, service.SendChatMessageInput{Body: "Continue the session"}); err != nil {
		t.Fatal(err)
	}
	if next := f.claimCollaborationRun(t); next.Run.SessionID != "shared-session" || next.Chat == nil || !next.Chat.AutoMode {
		t.Fatalf("session continuation = %q, chat = %+v", next.Run.SessionID, next.Chat)
	}
	var kinds []string
	for _, event := range publisher.Drain() {
		kinds = append(kinds, event.Type)
		if event.UserID != nil || !event.Shared {
			t.Fatalf("shared event has an incorrect audience: %+v", event)
		}
	}
	for _, kind := range []string{service.EventChatChanged, service.EventChatMessageChanged, service.EventRunChanged, service.EventRunInputChanged, service.EventRunEventCreated} {
		if !slices.Contains(kinds, kind) {
			t.Errorf("missing shared %s event in %v", kind, kinds)
		}
	}
}

func TestTeamModeSetupTokenConcurrentExchange(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	setup := service.NewSetupTokenService(f.pool, q, statusClock)
	row, plain, err := setup.Create(ctx, f.ws, f.owner)
	if err != nil || row.TokenHash == plain || row.TokenHash != auth.HashAccessToken(plain) || row.ExpiresAt.Sub(row.CreatedAt) != 30*time.Minute {
		t.Fatalf("create setup token: %v", err)
	}
	principal, err := setup.Authenticate(ctx, plain)
	if err != nil || principal.UserID != f.owner || principal.Workspace.ID != f.ws {
		t.Fatalf("setup principal = %+v, %v", principal, err)
	}
	if _, _, err := setup.Exchange(ctx, principal, "invalid\nname"); err == nil {
		t.Fatal("exchange accepted invalid machine name")
	}
	type exchangeResult struct {
		token db.AccessToken
		err   error
	}
	results := make(chan exchangeResult, 2)
	for range 2 {
		go func() {
			token, _, err := setup.Exchange(ctx, principal, "Workstation")
			results <- exchangeResult{token, err}
		}()
	}
	successes := 0
	for range 2 {
		result := <-results
		if errors.Is(result.err, service.ErrInvalidSetupToken) {
			continue
		}
		if result.err != nil || result.token.Name != "Daemon setup · Workstation" ||
			!result.token.ExpiresAt.Time.Equal(statusClock().Add(90*24*time.Hour)) {
			t.Fatalf("exchange = %+v, %v", result.token, result.err)
		}
		successes++
	}
	tokens, err := service.NewTokenService(q, statusClock).List(ctx, f.owner)
	if err != nil || successes != 1 || len(tokens) != 1 {
		t.Fatalf("successful exchanges = %d, PAT count = %d, %v", successes, len(tokens), err)
	}
	if _, err := setup.Authenticate(ctx, plain); !errors.Is(err, service.ErrInvalidSetupToken) {
		t.Fatalf("authenticate consumed token = %v", err)
	}

	member := createWorkspaceUser(t, q, "setup-member@example.com")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
	_, plain, err = setup.Create(ctx, f.ws, member)
	if err != nil {
		t.Fatal(err)
	}
	principal, err = setup.Authenticate(ctx, plain)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.NewWorkspaceService(f.pool, q, statusClock).RemoveMember(ctx, f.ws, f.owner, member); err != nil {
		t.Fatal(err)
	}
	if _, err := setup.Authenticate(ctx, plain); !errors.Is(err, service.ErrInvalidSetupToken) {
		t.Fatalf("authenticate removed member's setup credential = %v", err)
	}
	if _, _, err := setup.Exchange(ctx, principal, "Workstation"); !errors.Is(err, service.ErrInvalidSetupToken) {
		t.Fatalf("exchange using a principal authenticated before removal = %v", err)
	}
}
