package service_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

// codeMailbox records the codes the account service emails.
type codeMailbox struct {
	mu        sync.Mutex
	login     []string
	deletion  []string
	languages []string
}

func (m *codeMailbox) SendVerificationCode(_ context.Context, _, code, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.login = append(m.login, code)
	return nil
}

func (m *codeMailbox) SendAccountDeletionCode(_ context.Context, _, code, language string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletion = append(m.deletion, code)
	m.languages = append(m.languages, language)
	return nil
}

func (*codeMailbox) SendWorkspaceInvite(context.Context, string, string, string, string, string) error {
	return nil
}

func (m *codeMailbox) last(t *testing.T, codes *[]string) string {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(*codes) == 0 {
		t.Fatal("no code was emailed")
	}
	return (*codes)[len(*codes)-1]
}

type deletionClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *deletionClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *deletionClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type accountDeletionFixture struct {
	pool       *pgxpool.Pool
	q          *db.Queries
	clock      *deletionClock
	mail       *codeMailbox
	account    *service.AccountService
	workspaces *service.WorkspaceService
	alice      db.User

	mu              sync.Mutex
	deletedHooks    []uuid.UUID
	departedMembers [][2]uuid.UUID
}

func newAccountDeletionFixture(t *testing.T) *accountDeletionFixture {
	t.Helper()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	f := &accountDeletionFixture{
		pool: pool, q: q, mail: &codeMailbox{},
		clock: &deletionClock{now: time.Now().UTC().Truncate(time.Microsecond)},
	}
	f.workspaces = service.NewWorkspaceService(pool, q, f.clock.Now)
	f.workspaces.OnWorkspaceDeleted = func(id uuid.UUID) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.deletedHooks = append(f.deletedHooks, id)
	}
	f.workspaces.OnMemberRemoved = func(wsID, userID uuid.UUID) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.departedMembers = append(f.departedMembers, [2]uuid.UUID{wsID, userID})
	}
	cfg := config.Config{AllowSignup: true, JWTSecret: []byte("0123456789abcdef0123456789abcdef")}
	f.account = service.NewAccountService(pool, q, cfg, f.clock.Now, slog.New(slog.DiscardHandler))
	f.account.SetMailer(f.mail)
	f.account.Workspaces = f.workspaces
	alice, err := q.CreateUser(t.Context(), db.CreateUserParams{Email: "alice@example.com", Name: "Alice"})
	if err != nil {
		t.Fatal(err)
	}
	f.alice = alice
	return f
}

func (f *accountDeletionFixture) workspace(t *testing.T, owner uuid.UUID, slug string, members map[uuid.UUID]string) uuid.UUID {
	t.Helper()
	ws, err := f.workspaces.Create(t.Context(), owner, service.CreateWorkspaceInput{Name: slug, Slug: slug})
	if err != nil {
		t.Fatal(err)
	}
	for userID, role := range members {
		testutil.AddWorkspaceMember(t, f.pool, ws.ID, userID, role)
	}
	return ws.ID
}

func (f *accountDeletionFixture) sendCode(t *testing.T) string {
	t.Helper()
	if _, err := f.account.SendAccountDeletionCode(t.Context(), f.alice.ID, f.alice.Email, "en"); err != nil {
		t.Fatalf("SendAccountDeletionCode() = %v", err)
	}
	return f.mail.last(t, &f.mail.deletion)
}

func (f *accountDeletionFixture) deleteAccount(code string, confirmed ...uuid.UUID) error {
	return f.account.DeleteAccount(context.Background(), f.alice.ID, service.DeleteAccountInput{
		Email: f.alice.Email, Code: code, WorkspaceIDsToDelete: confirmed,
	})
}

func (f *accountDeletionFixture) codeAttempts(t *testing.T) int32 {
	t.Helper()
	pending, err := f.q.GetAccountDeletionCode(t.Context(), f.alice.ID)
	if err != nil {
		t.Fatalf("load deletion code: %v", err)
	}
	return pending.Attempts
}

func (f *accountDeletionFixture) workspaceDeleted(t *testing.T, wsID uuid.UUID) bool {
	t.Helper()
	deleted, err := f.q.IsWorkspaceDeleted(t.Context(), wsID)
	if err != nil {
		t.Fatal(err)
	}
	return deleted
}

func (f *accountDeletionFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func requireValidationField(t *testing.T, err error, field string) {
	t.Helper()
	var validation service.ErrValidation
	if !errors.As(err, &validation) || validation.Field != field {
		t.Fatalf("error = %v, want a validation error on %q", err, field)
	}
}

func deletionWorkspaceIDs(workspaces []service.AccountDeletionWorkspace) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(workspaces))
	for _, workspace := range workspaces {
		ids = append(ids, workspace.ID)
	}
	return ids
}

func TestAccountDeletionPreflightClassifiesWorkspaces(t *testing.T) {
	t.Parallel()
	f := newAccountDeletionFixture(t)
	alice := f.alice.ID
	bob := createWorkspaceUser(t, f.q, "bob@example.com")
	carol := createWorkspaceUser(t, f.q, "carol@example.com")
	solo := f.workspace(t, alice, "solo-space", nil)
	blocked := f.workspace(t, alice, "blocked-space", map[uuid.UUID]string{bob: service.RoleMember})
	coOwned := f.workspace(t, alice, "co-owned", map[uuid.UUID]string{carol: service.RoleOwner, bob: service.RoleMember})
	joined := f.workspace(t, carol, "joined-space", map[uuid.UUID]string{alice: service.RoleAdmin})
	gone := f.workspace(t, alice, "gone-space", nil)
	if err := f.workspaces.Delete(t.Context(), gone, alice); err != nil {
		t.Fatal(err)
	}

	plan, err := f.account.AccountDeletionPreflight(t.Context(), alice)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Email != f.alice.Email || plan.CanDelete {
		t.Fatalf("plan = %+v, want blocked plan for %s", plan, f.alice.Email)
	}
	want := service.AccountDeletionBlocker{Kind: service.AccountDeletionBlockerSoleOwner, Workspace: service.AccountDeletionWorkspace{
		ID: blocked, Name: "blocked-space", Slug: "blocked-space", Role: service.RoleOwner, MemberCount: 2,
	}}
	if len(plan.Blockers) != 1 || plan.Blockers[0] != want {
		t.Fatalf("blockers = %+v, want %+v", plan.Blockers, want)
	}
	if got := deletionWorkspaceIDs(plan.WorkspacesToDelete); !slices.Equal(got, []uuid.UUID{solo}) {
		t.Fatalf("workspaces to delete = %v, want only %s", got, solo)
	}
	if got := deletionWorkspaceIDs(plan.WorkspacesToLeave); !slices.Equal(got, []uuid.UUID{coOwned, joined}) {
		t.Fatalf("workspaces to leave = %v, want %s and %s", got, coOwned, joined)
	}
	if left := plan.WorkspacesToLeave[1]; left.Role != service.RoleAdmin || left.MemberCount != 2 {
		t.Fatalf("joined workspace = %+v", left)
	}
}

func TestSendAccountDeletionCodeChecksEmailBlockersAndCooldown(t *testing.T) {
	t.Parallel()
	f := newAccountDeletionFixture(t)
	alice := f.alice.ID
	bob := createWorkspaceUser(t, f.q, "bob@example.com")
	team := f.workspace(t, alice, "team-space", map[uuid.UUID]string{bob: service.RoleMember})

	_, err := f.account.SendAccountDeletionCode(t.Context(), alice, "bob@example.com", "en")
	requireValidationField(t, err, "email")
	if _, err := f.account.SendAccountDeletionCode(t.Context(), alice, f.alice.Email, "en"); !errors.Is(err, service.ErrAccountDeletionBlocked) {
		t.Fatalf("blocked SendAccountDeletionCode() = %v", err)
	}
	if _, err := f.q.GetAccountDeletionCode(t.Context(), alice); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("refused requests stored a code: %v", err)
	}

	if _, err := f.workspaces.UpdateMemberRole(t.Context(), team, alice, bob, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if devCode, err := f.account.SendAccountDeletionCode(t.Context(), alice, "  ALICE@Example.com ", "en"); err != nil || devCode != "" {
		t.Fatalf("SendAccountDeletionCode() = %q, %v", devCode, err)
	}
	code := f.mail.last(t, &f.mail.deletion)
	if len(f.mail.login) != 0 || f.mail.languages[0] != "en" {
		t.Fatalf("mail = %+v, want one deletion code in the request language", f.mail)
	}
	pending, err := f.q.GetAccountDeletionCode(t.Context(), alice)
	if err != nil {
		t.Fatal(err)
	}
	if pending.CodeHash == auth.HashCode(code) || pending.CodeHash != auth.HashAccountDeletionCode([]byte("0123456789abcdef0123456789abcdef"), alice, code) {
		t.Fatal("the deletion code must be stored as a keyed digest bound to the account")
	}
	if !pending.ExpiresAt.Equal(f.clock.Now().Add(service.CodeTTL)) {
		t.Fatalf("code expires at %v, want %v", pending.ExpiresAt, f.clock.Now().Add(service.CodeTTL))
	}

	var limited service.ErrRateLimited
	if _, err := f.account.SendAccountDeletionCode(t.Context(), alice, f.alice.Email, "en"); !errors.As(err, &limited) || limited.RetryAfter != time.Minute {
		t.Fatalf("immediate resend = %v, want retry after a minute", err)
	}
	f.clock.Advance(59 * time.Second)
	if _, err := f.account.SendAccountDeletionCode(t.Context(), alice, f.alice.Email, "en"); !errors.As(err, &limited) || limited.RetryAfter != time.Second {
		t.Fatalf("resend after 59s = %v, want retry after a second", err)
	}
	f.clock.Advance(time.Second)
	if err := f.deleteAccount("not-the-code"); err == nil {
		t.Fatal("wrong code accepted")
	}
	f.sendCode(t)
	if attempts := f.codeAttempts(t); attempts != 0 {
		t.Fatalf("attempts after a new code = %d, want 0", attempts)
	}
}

func TestDeleteAccountCodeIsSeparateLimitedAndExpires(t *testing.T) {
	t.Parallel()
	f := newAccountDeletionFixture(t)
	solo := f.workspace(t, f.alice.ID, "solo-space", nil)
	deletion := f.sendCode(t)

	// A sign-in code for the same address never deletes the account.
	parsed, err := strconv.Atoi(deletion)
	if err != nil {
		t.Fatal(err)
	}
	login := strconv.Itoa(100000 + (parsed+1)%900000)
	if _, err := f.q.CreateVerificationCode(t.Context(), db.CreateVerificationCodeParams{
		Email: f.alice.Email, CodeHash: auth.HashCode(login), ExpiresAt: f.clock.Now().Add(service.CodeTTL), CreatedAt: f.clock.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	requireValidationField(t, f.deleteAccount(login, solo), "code")
	// And the deletion code never signs in.
	if _, _, err := f.account.VerifyCode(t.Context(), f.alice.Email, deletion); !errors.Is(err, service.ErrInvalidCode) {
		t.Fatalf("VerifyCode(deletion code) = %v, want ErrInvalidCode", err)
	}

	for range 4 {
		requireValidationField(t, f.deleteAccount("000000", solo), "code")
	}
	if attempts := f.codeAttempts(t); attempts != 5 {
		t.Fatalf("attempts = %d, want 5", attempts)
	}
	requireValidationField(t, f.deleteAccount(deletion, solo), "code")
	if _, err := f.account.GetUserByID(t.Context(), f.alice.ID); err != nil || f.workspaceDeleted(t, solo) {
		t.Fatalf("a spent code deleted something: user error %v", err)
	}

	f.clock.Advance(time.Minute)
	fresh := f.sendCode(t)
	f.clock.Advance(service.CodeTTL)
	requireValidationField(t, f.deleteAccount(fresh, solo), "code")
	if _, err := f.account.GetUserByID(t.Context(), f.alice.ID); err != nil {
		t.Fatalf("an expired code deleted the account: %v", err)
	}
}

func TestDeleteAccountRefusesAPlanThatChangedUnderIt(t *testing.T) {
	t.Parallel()
	f := newAccountDeletionFixture(t)
	alice := f.alice.ID
	bob := createWorkspaceUser(t, f.q, "bob@example.com")
	carol := createWorkspaceUser(t, f.q, "carol@example.com")
	solo := f.workspace(t, alice, "solo-space", nil)
	shared := f.workspace(t, alice, "shared-space", map[uuid.UUID]string{bob: service.RoleOwner})
	team := f.workspace(t, alice, "team-space", map[uuid.UUID]string{carol: service.RoleOwner, bob: service.RoleMember})
	code := f.sendCode(t)

	plan, err := f.account.AccountDeletionPreflight(t.Context(), alice)
	if err != nil || !slices.Equal(deletionWorkspaceIDs(plan.WorkspacesToDelete), []uuid.UUID{solo}) {
		t.Fatalf("preflight = %+v, %v", plan, err)
	}
	// Bob leaves after the preflight, so the shared workspace would now go too.
	if err := f.workspaces.RemoveMember(t.Context(), shared, bob, bob); err != nil {
		t.Fatal(err)
	}
	if err := f.deleteAccount(code, solo); !errors.Is(err, service.ErrAccountDeletionChanged) {
		t.Fatalf("DeleteAccount(stale confirmation) = %v, want ErrAccountDeletionChanged", err)
	}
	// Carol leaves too, which makes Alice the only owner of a team with Bob in it.
	if err := f.workspaces.RemoveMember(t.Context(), team, carol, carol); err != nil {
		t.Fatal(err)
	}
	if err := f.deleteAccount(code, solo, shared); !errors.Is(err, service.ErrAccountDeletionBlocked) {
		t.Fatalf("DeleteAccount(new sole owner) = %v, want ErrAccountDeletionBlocked", err)
	}
	if f.workspaceDeleted(t, solo) || f.workspaceDeleted(t, shared) || f.codeAttempts(t) != 0 || len(f.deletedHooks) != 0 {
		t.Fatal("a refused deletion changed workspaces or spent the code")
	}

	if _, err := f.workspaces.UpdateMemberRole(t.Context(), team, alice, bob, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	f.deletedHooks, f.departedMembers = nil, nil
	// Order and duplicates in the confirmation do not matter.
	if err := f.deleteAccount(code, shared, solo, shared); err != nil {
		t.Fatalf("DeleteAccount() = %v", err)
	}
	if !f.workspaceDeleted(t, solo) || !f.workspaceDeleted(t, shared) || f.workspaceDeleted(t, team) {
		t.Fatal("deletion did not delete exactly the confirmed workspaces")
	}
	slices.SortFunc(f.deletedHooks, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	want := []uuid.UUID{solo, shared}
	slices.SortFunc(want, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	if !slices.Equal(f.deletedHooks, want) || !slices.Equal(f.departedMembers, [][2]uuid.UUID{{team, alice}}) {
		t.Fatalf("hooks = deleted %v, departed %v", f.deletedHooks, f.departedMembers)
	}
}

func TestDeleteAccountLeavesWorkspacesKeepsAuthoredWorkAndFreesTheEmail(t *testing.T) {
	t.Parallel()
	f := newAccountDeletionFixture(t)
	ctx := t.Context()
	alice := f.alice.ID
	bob := createWorkspaceUser(t, f.q, "bob@example.com")
	solo := f.workspace(t, alice, "solo-space", nil)
	team := f.workspace(t, alice, "team-space", map[uuid.UUID]string{bob: service.RoleOwner})
	other := f.workspace(t, bob, "other-space", map[uuid.UUID]string{alice: service.RoleMember})

	if _, err := f.account.UpdateProfile(ctx, alice, service.UpdateProfileInput{
		AboutMe: new("Writes the release notes"), InterfaceLanguage: new("en"), SetTimezone: true, Timezone: new("Asia/Shanghai"),
	}); err != nil {
		t.Fatal(err)
	}
	actor := service.Actor{Type: service.ActorMember, ID: alice}
	statuses := service.NewStatusService(f.pool, f.q, f.clock.Now, service.StatusUsage{})
	issues := service.NewIssueService(f.pool, f.q, f.clock.Now, statuses, &service.IssueDeleteHooks{})
	issue, err := issues.Create(ctx, team, actor, service.IssueInput{Title: new("Written by Alice")})
	if err != nil {
		t.Fatal(err)
	}
	comment, err := service.NewCommentService(f.pool, f.q, f.clock.Now, service.CommentHooks{}).
		Create(ctx, team, issue.ID.String(), actor, service.CreateCommentInput{Body: "Notes from Alice"})
	if err != nil {
		t.Fatal(err)
	}
	project, err := service.NewProjectService(f.pool, f.q, f.clock.Now, nil).Create(ctx, team, alice, service.ProjectInput{Name: new("Launch")})
	if err != nil {
		t.Fatal(err)
	}
	runtimeID := testutil.InsertRuntime(t, f.pool, team, alice, f.clock.Now())
	agentID := testutil.InsertAgent(t, f.pool, team, alice, runtimeID, "Helper", false)
	sharedAgent := testutil.InsertAgent(t, f.pool, other, bob, uuid.Nil, "Shared helper", false)
	var runID uuid.UUID
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO mcp_personal_connections(workspace_id,mcp_server_id,user_id,secret_key_version,access_token_enc)
			VALUES($1,gen_random_uuid(),$3,1,'fixture'),($2,gen_random_uuid(),$3,1,'fixture'),($2,gen_random_uuid(),$4,1,'fixture')`, []any{solo, team, alice, bob}},
		{`UPDATE issues SET owner_id = $2 WHERE id = $1`, []any{issue.ID, alice}},
		{`UPDATE agents SET visibility = 'members' WHERE workspace_id = $1 AND id = $2`, []any{other, sharedAgent}},
		{`INSERT INTO agent_shared_members (workspace_id, agent_id, user_id) VALUES ($1, $2, $3)`, []any{other, sharedAgent, alice}},
		{`INSERT INTO pins (workspace_id, user_id, item_type, item_id, position, created_at)
			VALUES ($1, $2, 'issue', $3, 0, now()), ($1, $4, 'issue', $3, 0, now())`, []any{team, alice, issue.ID, bob}},
		{`INSERT INTO issue_views (workspace_id, owner_id, name, layout, filters, shared, created_at, updated_at)
			VALUES ($1, $2, 'Mine', 'list', '{}', false, now(), now()), ($1, $2, 'Team board', 'board', '{}', true, now(), now()),
			($1, $3, 'Bob', 'list', '{}', false, now(), now())`, []any{team, alice, bob}},
		{`INSERT INTO quick_actions (workspace_id, name, prompt, created_by, visibility)
			VALUES ($1, 'Private', 'Summarize', $2, 'private'), ($1, 'Shared', 'Summarize', $2, 'workspace')`, []any{team, alice}},
		{`INSERT INTO autopilots (workspace_id, name, trigger_kind, cron_expression, next_run_at, created_by)
			VALUES ($1, 'Alice nightly', 'schedule', '0 0 * * *', now() + interval '1 hour', $2),
			($1, 'Bob nightly', 'schedule', '0 0 * * *', now() + interval '1 hour', $3)`, []any{team, alice, bob}},
		{`INSERT INTO project_subscribers (workspace_id, project_id, user_id, created_at) VALUES ($1, $2, $3, now())`, []any{team, project.ID, alice}},
		{`INSERT INTO chat_pinned_agents (workspace_id, user_id, agent_id, position) VALUES ($1, $2, $3, 0)`, []any{team, alice, agentID}},
	} {
		if _, err := f.pool.Exec(ctx, step.sql, step.args...); err != nil {
			t.Fatalf("%s: %v", step.sql, err)
		}
	}
	if err := f.pool.QueryRow(ctx, `INSERT INTO runs (workspace_id, issue_id, agent_id, runtime_id, trigger_kind,
		triggered_by_type, triggered_by_id, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'assign', 'member', $5, 'queued', now(), now()) RETURNING id`,
		team, issue.ID, agentID, runtimeID, alice).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.account.CreateSession(ctx, alice, "email", "Browser", "127.0.0.1", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.NewTokenService(f.q, f.clock.Now).Create(ctx, alice, "CLI", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.UpsertOAuthIdentity(ctx, db.UpsertOAuthIdentityParams{
		Provider: "github", Subject: "gh-alice", UserID: alice, Email: f.alice.Email, CreatedAt: f.clock.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	code := f.sendCode(t)
	if err := f.account.DeleteAccount(ctx, alice, service.DeleteAccountInput{
		Email: "Alice@Example.com", Code: code, WorkspaceIDsToDelete: []uuid.UUID{solo},
	}); err != nil {
		t.Fatalf("DeleteAccount() = %v", err)
	}

	if !f.workspaceDeleted(t, solo) || f.workspaceDeleted(t, team) || f.workspaceDeleted(t, other) {
		t.Fatal("only the workspace nobody else belongs to is deleted")
	}
	if !slices.Equal(f.deletedHooks, []uuid.UUID{solo}) {
		t.Fatalf("deleted hooks = %v", f.deletedHooks)
	}
	departed := slices.Clone(f.departedMembers)
	slices.SortFunc(departed, func(a, b [2]uuid.UUID) int { return slices.Compare(a[0][:], b[0][:]) })
	want := [][2]uuid.UUID{{team, alice}, {other, alice}}
	slices.SortFunc(want, func(a, b [2]uuid.UUID) int { return slices.Compare(a[0][:], b[0][:]) })
	if !slices.Equal(departed, want) {
		t.Fatalf("departed hooks = %v, want %v", departed, want)
	}
	for _, check := range []struct {
		name string
		sql  string
		args []any
		want int
	}{
		{"deleted member app connections", `SELECT count(*) FROM mcp_personal_connections WHERE workspace_id IN ($1,$2) AND user_id=$3`, []any{solo, team, alice}, 0},
		{"other member app connection", `SELECT count(*) FROM mcp_personal_connections WHERE workspace_id=$1 AND user_id=$2`, []any{team, bob}, 1},
		{"memberships in kept workspaces", `SELECT count(*) FROM members WHERE user_id = $1 AND workspace_id <> $2`, []any{alice, solo}, 0},
		{"authored issue", `SELECT count(*) FROM issues WHERE id = $1 AND creator_type = 'member' AND creator_id = $2 AND owner_id IS NULL`, []any{issue.ID, alice}, 1},
		{"authored comment", `SELECT count(*) FROM comments WHERE id = $1 AND author_type = 'member' AND author_id = $2`, []any{comment.ID, alice}, 1},
		{"own pins", `SELECT count(*) FROM pins WHERE user_id = $1`, []any{alice}, 0},
		{"other pins", `SELECT count(*) FROM pins WHERE user_id = $1`, []any{bob}, 1},
		{"own saved views", `SELECT count(*) FROM issue_views WHERE owner_id = $1`, []any{alice}, 0},
		{"other saved views", `SELECT count(*) FROM issue_views WHERE owner_id = $1`, []any{bob}, 1},
		{"private quick actions", `SELECT count(*) FROM quick_actions WHERE created_by = $1 AND visibility = 'private'`, []any{alice}, 0},
		{"workspace quick actions", `SELECT count(*) FROM quick_actions WHERE created_by = $1 AND visibility = 'workspace'`, []any{alice}, 1},
		{"paused autopilots", `SELECT count(*) FROM autopilots WHERE created_by = $1 AND NOT enabled AND next_run_at IS NULL`, []any{alice}, 1},
		{"other autopilots", `SELECT count(*) FROM autopilots WHERE created_by = $1 AND enabled`, []any{bob}, 1},
		{"project subscriptions", `SELECT count(*) FROM project_subscribers WHERE user_id = $1`, []any{alice}, 0},
		{"agent grants", `SELECT count(*) FROM agent_shared_members WHERE workspace_id = $1 AND agent_id = $2 AND user_id = $3`, []any{other, sharedAgent, alice}, 0},
		{"pinned chat agents", `SELECT count(*) FROM chat_pinned_agents WHERE user_id = $1`, []any{alice}, 0},
		{"cancelled member run", `SELECT count(*) FROM runs WHERE id = $1 AND status = 'cancelled'`, []any{runID}, 1},
		{"sessions", `SELECT count(*) FROM user_sessions WHERE user_id = $1`, []any{alice}, 0},
		{"access tokens", `SELECT count(*) FROM access_tokens WHERE user_id = $1`, []any{alice}, 0},
		{"sign-in identities", `SELECT count(*) FROM oauth_identities WHERE user_id = $1`, []any{alice}, 0},
		{"deletion codes", `SELECT count(*) FROM account_deletion_codes WHERE user_id = $1`, []any{alice}, 0},
	} {
		if got := f.count(t, check.sql, check.args...); got != check.want {
			t.Errorf("%s = %d, want %d", check.name, got, check.want)
		}
	}

	tombstone, err := f.q.GetUserByID(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	if !tombstone.DeletedAt.Valid || !tombstone.DeletedAt.Time.Equal(f.clock.Now()) ||
		tombstone.Email != "deleted+"+alice.String()+"@deleted.invalid" || tombstone.Name != "Deleted User" ||
		tombstone.AboutMe != "" || tombstone.Avatar != "" || tombstone.Timezone.Valid || tombstone.InterfaceLanguage != "" {
		t.Fatalf("tombstone = %+v", tombstone)
	}
	if _, err := f.account.GetUserByID(ctx, alice); !errors.Is(err, service.ErrUserNotFound) {
		t.Fatalf("GetUserByID(deleted) = %v, want ErrUserNotFound", err)
	}
	if err := f.deleteAccount(code, solo); !errors.Is(err, service.ErrUserNotFound) {
		t.Fatalf("second DeleteAccount() = %v, want ErrUserNotFound", err)
	}

	// The address is free again: signing in creates a new account.
	if _, err := f.account.SendCode(ctx, "alice@example.com", "en"); err != nil {
		t.Fatal(err)
	}
	fresh, isNew, err := f.account.VerifyCode(ctx, "alice@example.com", f.mail.last(t, &f.mail.login))
	if err != nil || !isNew || fresh.ID == alice || fresh.DeletedAt.Valid {
		t.Fatalf("sign up again = %+v, new %v, %v", fresh, isNew, err)
	}
}

func TestDeletedAccountCannotSignIn(t *testing.T) {
	t.Parallel()
	f := newAccountDeletionFixture(t)
	ctx := t.Context()
	solo := f.workspace(t, f.alice.ID, "solo-space", nil)
	if err := f.deleteAccount(f.sendCode(t), solo); err != nil {
		t.Fatal(err)
	}
	tombstoneEmail := "deleted+" + f.alice.ID.String() + "@deleted.invalid"
	if _, err := f.account.SendCode(ctx, tombstoneEmail, "en"); !errors.Is(err, service.ErrSignupNotAllowed) {
		t.Fatalf("SendCode(tombstone) = %v, want ErrSignupNotAllowed", err)
	}
	if _, err := f.q.CreateVerificationCode(ctx, db.CreateVerificationCodeParams{
		Email: tombstoneEmail, CodeHash: auth.HashCode("246810"), ExpiresAt: f.clock.Now().Add(service.CodeTTL), CreatedAt: f.clock.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.account.VerifyCode(ctx, tombstoneEmail, "246810"); !errors.Is(err, service.ErrInvalidCode) {
		t.Fatalf("VerifyCode(tombstone) = %v, want ErrInvalidCode", err)
	}

	// An identity still bound to the tombstone signs in a new account by email and moves to it.
	if _, err := f.q.UpsertOAuthIdentity(ctx, db.UpsertOAuthIdentityParams{
		Provider: "github", Subject: "gh-alice", UserID: f.alice.ID, Email: "alice@example.com", CreatedAt: f.clock.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	user, err := f.account.CompleteOAuthLogin(ctx, "github", "gh-alice", "alice@example.com", "Alice")
	if err != nil || user.ID == f.alice.ID || user.DeletedAt.Valid || user.Email != "alice@example.com" {
		t.Fatalf("CompleteOAuthLogin() = %+v, %v", user, err)
	}
	identity, err := f.q.GetOAuthIdentity(ctx, db.GetOAuthIdentityParams{Provider: "github", Subject: "gh-alice"})
	if err != nil || identity.UserID != user.ID {
		t.Fatalf("identity = %+v, %v; want it bound to %s", identity, err, user.ID)
	}
}

func TestDeleteAccountWithoutWorkspaces(t *testing.T) {
	t.Parallel()
	f := newAccountDeletionFixture(t)
	plan, err := f.account.AccountDeletionPreflight(t.Context(), f.alice.ID)
	if err != nil || !plan.CanDelete || len(plan.WorkspacesToDelete)+len(plan.WorkspacesToLeave)+len(plan.Blockers) != 0 {
		t.Fatalf("preflight = %+v, %v", plan, err)
	}
	if err := f.deleteAccount(f.sendCode(t)); err != nil {
		t.Fatalf("DeleteAccount() = %v", err)
	}
	if _, err := f.account.GetUserByID(t.Context(), f.alice.ID); !errors.Is(err, service.ErrUserNotFound) {
		t.Fatalf("GetUserByID(deleted) = %v", err)
	}
}
