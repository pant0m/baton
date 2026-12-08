package service_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"

	"github.com/google/uuid"
)

type appFixture struct {
	runFixture
	mcp     *service.MCPService
	app     service.WorkspaceMCPServer
	refresh *atomic.Bool
	changed [][]uuid.UUID
	// oauthClient reaches the fixture's token endpoint.
	oauthClient *http.Client
}

const appCallback = "https://baton.example.test/api/mcp/oauth/callback"

// newAppFixture serves authorization codes as "access-<code>" and accepts
// refresh grants only while refresh is set.
func newAppFixture(t *testing.T) *appFixture {
	t.Helper()
	f := &appFixture{runFixture: newRunFixture(t), refresh: &atomic.Bool{}}
	oauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.FormValue("grant_type") == "refresh_token" && f.refresh.Load():
			json.NewEncoder(w).Encode(map[string]string{"access_token": "access-renewed"})
		case r.FormValue("grant_type") == "authorization_code":
			json.NewEncoder(w).Encode(map[string]string{"access_token": "access-" + r.FormValue("code"), "refresh_token": "refresh-" + r.FormValue("code")})
		default:
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		}
	}))
	t.Cleanup(oauth.Close)
	f.oauthClient = oauth.Client()
	f.mcp = service.NewMCPService(f.pool, f.q, statusClock)
	f.mcp.SetOAuthConfig(nil, "test", false, f.oauthClient)
	f.mcp.OnAppAccessChanged = func(ws uuid.UUID, agents []uuid.UUID) {
		if ws != f.ws {
			t.Error("access change reported for another workspace")
		}
		f.changed = append(f.changed, agents)
	}
	f.runs.MCP = f.mcp
	f.runs.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	var err error
	f.app, err = f.mcp.Create(t.Context(), f.ws, f.owner, service.MCPInput{Name: new("remote"), Transport: new("http"),
		URL: new("https://resource.example.test/mcp"), AllowedAccounts: new("both"), OAuthEnabled: new(true),
		OAuthClientID: new("fixture"), OAuthAuthURL: new(oauth.URL + "/authorize"), OAuthTokenURL: new(oauth.URL + "/token")})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *appFixture) connect(t *testing.T, user uuid.UUID, code, scope string) {
	t.Helper()
	var start service.MCPOAuthStartResult
	var err error
	if scope == "personal" {
		start, err = f.mcp.StartPersonalOAuth(t.Context(), f.ws, f.app.ID, user, appCallback, false)
	} else {
		start, err = f.mcp.StartOAuth(t.Context(), f.ws, f.app.ID, user, appCallback, "settings")
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.mcp.CompleteOAuthCallback(t.Context(), user, start.State, code, appCallback); err != nil {
		t.Fatal(err)
	}
}

func (f *appFixture) claimAs(t *testing.T, user uuid.UUID) *protocol.RunExecutionBundle {
	t.Helper()
	ctx := t.Context()
	id := f.seedRun(t, f.createRunIssue(t, "todo").ID)
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET app_user_id=$3 WHERE workspace_id=$1 AND id=$2`, f.ws, id, user); err != nil {
		t.Fatal(err)
	}
	bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle == nil {
		t.Fatalf("claim: %v", err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET status='completed' WHERE workspace_id=$1 AND id=$2`, f.ws, id); err != nil {
		t.Fatal(err)
	}
	return bundle
}

func (f *appFixture) view(t *testing.T, user uuid.UUID) service.AppView {
	t.Helper()
	apps, err := f.mcp.ListApps(t.Context(), f.ws, user)
	if err != nil || len(apps) != 1 {
		t.Fatalf("list apps: %d %v", len(apps), err)
	}
	return apps[0]
}

func (f *appFixture) expire(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	if _, err := f.pool.Exec(ctx, `UPDATE mcp_personal_connections SET expires_at=$3 WHERE workspace_id=$1 AND mcp_server_id=$2`, f.ws, f.app.ID, statusClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE mcp_servers SET oauth_expires_at=$3 WHERE workspace_id=$1 AND id=$2`, f.ws, f.app.ID, statusClock()); err != nil {
		t.Fatal(err)
	}
}

func TestFailedAppRefreshAsksForReconnect(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t)
	ctx := t.Context()
	f.connect(t, f.owner, "team", "team")
	f.connect(t, f.owner, "owner", "personal")
	f.expire(t)
	if _, err := f.mcp.AssignScope(ctx, f.ws, f.agent, f.app.ID, true, "personal"); err != nil {
		t.Fatal(err)
	}
	if got := f.claimAs(t, f.owner); len(got.WorkspaceMCPServers) != 0 {
		t.Fatal("run used a personal account whose refresh failed")
	}
	if !f.view(t, f.owner).NeedsReconnect {
		t.Fatal("a failed personal refresh still reads as connected")
	}
	if _, err := f.mcp.AssignScope(ctx, f.ws, f.agent, f.app.ID, true, "team"); err != nil {
		t.Fatal(err)
	}
	f.claimAs(t, f.owner)
	if got := f.view(t, f.owner).OAuthStatus; got != "expired" {
		t.Fatalf("team status after a failed refresh = %q", got)
	}
	f.connect(t, f.owner, "team-again", "team")
	f.connect(t, f.owner, "owner-again", "personal")
	if got := f.view(t, f.owner); got.NeedsReconnect || got.OAuthStatus != "connected" {
		t.Fatalf("reconnect left needs_reconnect=%v status=%q", got.NeedsReconnect, got.OAuthStatus)
	}
	var open int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM inbox_items WHERE workspace_id=$1 AND user_id=$2 AND kind='app_connection_required'
		AND details->>'app_id'=$3 AND archived_at IS NULL`, f.ws, f.owner, f.app.ID.String()).Scan(&open); err != nil || open != 0 {
		t.Fatalf("reconnecting left %d open reconnect notices: %v", open, err)
	}
	f.expire(t)
	f.refresh.Store(true)
	if _, err := f.mcp.AssignScope(ctx, f.ws, f.agent, f.app.ID, true, "personal"); err != nil {
		t.Fatal(err)
	}
	if got := f.claimAs(t, f.owner); len(got.WorkspaceMCPServers) != 1 || got.WorkspaceMCPServers[0].Headers["Authorization"] != "Bearer access-renewed" {
		t.Fatal("a successful refresh was not used")
	}
	if f.view(t, f.owner).NeedsReconnect {
		t.Fatal("a successful refresh still asks for reconnection")
	}
}

func TestNarrowedAppPolicyIsStatedInRunContext(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t)
	ctx := t.Context()
	f.connect(t, f.owner, "team", "team")
	if _, err := f.mcp.AssignScope(ctx, f.ws, f.agent, f.app.ID, true, "team"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mcp.Update(ctx, f.ws, f.app.ID, service.MCPInput{AllowedAccounts: new("personal")}); err != nil {
		t.Fatal(err)
	}
	got := f.claimAs(t, f.owner)
	if len(got.WorkspaceMCPServers) != 0 {
		t.Fatal("run used a grant whose account type is no longer allowed")
	}
	if !strings.Contains(got.Agent.Instructions, "- remote: the app no longer allows the account type this agent was granted") {
		t.Fatalf("run context does not explain the omission:\n%s", got.Agent.Instructions)
	}
}

func TestAppOAuthReturnsToItsStartPage(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t)
	ctx := t.Context()
	start, err := f.mcp.StartOAuth(ctx, f.ws, f.app.ID, f.owner, appCallback, "apps")
	if err != nil {
		t.Fatal(err)
	}
	done, err := f.mcp.CompleteOAuthCallback(ctx, f.owner, start.State, "team", appCallback)
	if err != nil || done.ReturnTo != "apps" || done.WorkspaceSlug == "" {
		t.Fatalf("team flow from the Apps page returned to %+v, %v", done, err)
	}
	if _, err = f.mcp.StartOAuth(ctx, f.ws, f.app.ID, f.owner, appCallback, "elsewhere"); !errors.As(err, new(service.ErrValidation)) {
		t.Fatalf("unknown return page: %v", err)
	}
	start, err = f.mcp.StartOAuth(ctx, f.ws, f.app.ID, f.owner, appCallback, "settings")
	if err != nil {
		t.Fatal(err)
	}
	peer := addPhase3Member(t, f.runFixture, "peer@example.test", "member")
	if _, err = f.mcp.CancelOAuth(ctx, peer, start.State); !errors.Is(err, service.ErrMCPOAuthForbidden) {
		t.Fatalf("another member cancelled the flow: %v", err)
	}
	cancelled, err := f.mcp.CancelOAuth(ctx, f.owner, start.State)
	if err != nil || cancelled.ReturnTo != "settings" || cancelled.MCPServerID != f.app.ID {
		t.Fatalf("cancel = %+v, %v", cancelled, err)
	}
	if got := f.view(t, f.owner).OAuthStatus; got != "connected" {
		t.Fatalf("cancelling a reconnect left the team account %q", got)
	}
	if _, err = f.mcp.CompleteOAuthCallback(ctx, f.owner, start.State, "late", appCallback); !errors.Is(err, service.ErrMCPOAuthStateInvalid) {
		t.Fatalf("a cancelled flow completed: %v", err)
	}
	start, err = f.mcp.StartPersonalOAuth(ctx, f.ws, f.app.ID, peer, appCallback, false)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled, err = f.mcp.CancelOAuth(ctx, peer, start.State); err != nil || cancelled.ReturnTo != "apps" || cancelled.AccountScope != "personal" {
		t.Fatalf("personal cancel = %+v, %v", cancelled, err)
	}
}

func TestMachineOptionWithoutPersonalConnection(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t)
	if err := f.mcp.UpdatePersonalMachine(t.Context(), f.ws, f.app.ID, f.owner, true); !errors.Is(err, service.ErrAppConnectionNotFound) {
		t.Fatalf("machine option without a connection: %v", err)
	}
}

func TestAppCredentialChangesReportGrantedAgents(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t)
	ctx := t.Context()
	f.connect(t, f.owner, "team", "team")
	f.connect(t, f.owner, "owner", "personal")
	if _, err := f.mcp.AssignScope(ctx, f.ws, f.agent, f.app.ID, true, "personal"); err != nil {
		t.Fatal(err)
	}
	f.changed = nil
	expect := func(step string, want ...uuid.UUID) {
		t.Helper()
		if len(want) == 0 && len(f.changed) != 0 || len(want) > 0 && (len(f.changed) != 1 || !slices.Equal(f.changed[0], want)) {
			t.Fatalf("%s reported %v, want %v", step, f.changed, want)
		}
		f.changed = nil
	}
	if err := f.mcp.UpdatePersonalMachine(ctx, f.ws, f.app.ID, f.owner, true); err != nil {
		t.Fatal(err)
	}
	expect("machine option", f.agent)
	if _, err := f.mcp.DisconnectOAuth(ctx, f.ws, f.app.ID); err != nil {
		t.Fatal(err)
	}
	expect("team disconnect")
	if err := f.mcp.DisconnectPersonal(ctx, f.ws, f.app.ID, f.owner); err != nil {
		t.Fatal(err)
	}
	expect("personal disconnect", f.agent)
	if _, err := f.mcp.Update(ctx, f.ws, f.app.ID, service.MCPInput{Headers: map[string]*string{"X-Key": new("rotated")}}); err != nil {
		t.Fatal(err)
	}
	expect("credential change", f.agent)
	if err := f.mcp.Delete(ctx, f.ws, f.app.ID); err != nil {
		t.Fatal(err)
	}
	expect("removal", f.agent)
}

func TestAppNoticeNamesTheTaskThatNeededIt(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t)
	ctx := t.Context()
	if _, err := f.mcp.AssignScope(ctx, f.ws, f.agent, f.app.ID, true, "personal"); err != nil {
		t.Fatal(err)
	}
	bundle := f.claimAs(t, f.owner)
	var body string
	if err := f.pool.QueryRow(ctx, `SELECT body FROM inbox_items WHERE workspace_id=$1 AND user_id=$2 AND kind='app_connection_required'`, f.ws, f.owner).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body, "任务 "+bundle.Issue.Identifier+"「Run issue」") {
		t.Fatalf("notice does not name the task: %q", body)
	}
}

func TestExpiredTeamAccountIsLeftOutAndAdminsAskedOnce(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t)
	ctx := t.Context()
	admin := addPhase3Member(t, f.runFixture, "admin@example.test", "admin")
	member := addPhase3Member(t, f.runFixture, "member@example.test", "member")
	f.connect(t, f.owner, "team", "team")
	f.expire(t)
	if _, err := f.mcp.AssignScope(ctx, f.ws, f.agent, f.app.ID, true, "team"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got := f.claimAs(t, member)
		if len(got.WorkspaceMCPServers) != 0 {
			t.Fatal("run received a team token whose refresh failed")
		}
		if !strings.Contains(got.Agent.Instructions, "- remote: the team account's authorization has expired") {
			t.Fatalf("run context does not explain the omission:\n%s", got.Agent.Instructions)
		}
	}
	notices := func(user uuid.UUID) int {
		t.Helper()
		var n int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM inbox_items WHERE workspace_id=$1 AND user_id=$2 AND kind='app_connection_required' AND details->>'app_id'=$3`, f.ws, user, f.app.ID.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if notices(f.owner) != 1 || notices(admin) != 1 || notices(member) != 0 {
		t.Fatalf("notices owner=%d admin=%d member=%d, want 1 1 0", notices(f.owner), notices(admin), notices(member))
	}
	f.connect(t, f.owner, "team-again", "team")
	var open int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM inbox_items WHERE workspace_id=$1 AND kind='app_connection_required'
		AND details->>'app_id'=$2 AND archived_at IS NULL`, f.ws, f.app.ID.String()).Scan(&open); err != nil || open != 0 {
		t.Fatalf("reconnecting the team account left %d open notices: %v", open, err)
	}
	f.expire(t)
	f.claimAs(t, member)
	if notices(admin) != 2 {
		t.Fatal("a later failure after reconnecting did not ask again")
	}
}

// keepsSession runs one turn of an agent-assigned task triggered by the owner,
// applies change mid-run and reports whether the finished session may be parked.
func (f *appFixture) keepsSession(t *testing.T, scope string, change func()) bool {
	t.Helper()
	ctx := t.Context()
	if _, err := f.mcp.AssignScope(ctx, f.ws, f.agent, f.app.ID, true, scope); err != nil {
		t.Fatal(err)
	}
	assignee := service.Actor{Type: service.ActorAgent, ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Warm app check"), StatusKey: new("backlog"), Assignee: &assignee})
	if err != nil {
		t.Fatal(err)
	}
	runID := f.seedRun(t, issue.ID)
	if _, err := f.pool.Exec(ctx, `UPDATE runs SET app_user_id=$3 WHERE workspace_id=$1 AND id=$2`, f.ws, runID, f.owner); err != nil {
		t.Fatal(err)
	}
	if got := f.mustClaim(t, runID); len(got.WorkspaceMCPServers) != 1 {
		t.Fatalf("run started without the app: %+v", got.WorkspaceMCPServers)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.UpdateSession(ctx, f.ws, f.owner, runID, protocol.SessionUpdateRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, MainTurn: new(true), SessionID: "warm-app"}); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change()
	}
	fin := f.finishRequest("completed", "")
	fin.SessionID, fin.PromptAccepted = "warm-app", true
	resp, err := f.runs.FinishRun(ctx, f.ws, f.owner, runID, fin)
	if err != nil {
		t.Fatal(err)
	}
	return resp.KeepSession
}

func TestSessionIsNotParkedWithChangedAppAccess(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, scope string
		change      func(t *testing.T, f *appFixture)
		keep        bool
	}{
		{"unchanged personal account", "personal", nil, true},
		{"unchanged team account", "team", nil, true},
		{"personal account disconnected", "personal", func(t *testing.T, f *appFixture) {
			if err := f.mcp.DisconnectPersonal(t.Context(), f.ws, f.app.ID, f.owner); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"personal account reconnected", "personal", func(t *testing.T, f *appFixture) {
			later := service.NewMCPService(f.pool, f.q, func() time.Time { return statusNow.Add(time.Minute) })
			later.SetOAuthConfig(nil, "test", false, f.oauthClient)
			f.mcp = later
			f.connect(t, f.owner, "owner-again", "personal")
		}, false},
		{"team account disconnected", "team", func(t *testing.T, f *appFixture) {
			if _, err := f.mcp.DisconnectOAuth(t.Context(), f.ws, f.app.ID); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"app removed", "team", func(t *testing.T, f *appFixture) {
			if err := f.mcp.Delete(t.Context(), f.ws, f.app.ID); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newAppFixture(t)
			f.connect(t, f.owner, "team", "team")
			f.connect(t, f.owner, "owner", "personal")
			var change func()
			if c.change != nil {
				change = func() { c.change(t, f) }
			}
			if got := f.keepsSession(t, c.scope, change); got != c.keep {
				t.Fatalf("KeepSession = %v, want %v", got, c.keep)
			}
		})
	}
}
