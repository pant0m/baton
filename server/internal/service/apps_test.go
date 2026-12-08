package service_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"baton/server/internal/service"

	"github.com/google/uuid"
)

func TestPersonalAppAccountAtClaim(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	peer := addPhase3Member(t, f, "peer@example.test", "member")
	guest := addPhase3Member(t, f, "guest@example.test", "guest")
	var refreshes atomic.Int32
	oauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("grant_type") == "refresh_token" && r.FormValue("refresh_token") == "refresh-peer" {
			refreshes.Add(1)
			json.NewEncoder(w).Encode(map[string]string{"access_token": "access-renewed-peer"})
			return
		}
		if r.FormValue("grant_type") != "authorization_code" {
			http.Error(w, "invalid grant", 400)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "access-" + r.FormValue("code"), "refresh_token": "refresh-" + r.FormValue("code")})
	}))
	defer oauth.Close()
	m := service.NewMCPService(f.pool, f.q, statusClock)
	m.SetOAuthConfig(nil, "test", false, oauth.Client())
	f.runs.MCP = m
	f.runs.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	app, err := m.Create(ctx, f.ws, f.owner, service.MCPInput{Name: new("remote"), Transport: new("http"), URL: new("https://resource.example.test/mcp"), AllowedAccounts: new("both"), OAuthEnabled: new(true), OAuthClientID: new("fixture"), OAuthAuthURL: new(oauth.URL + "/authorize"), OAuthTokenURL: new(oauth.URL + "/token")})
	if err != nil {
		t.Fatal(err)
	}
	dest := "https://baton.example.test/api/mcp/oauth/callback"
	connect := func(user uuid.UUID, code string, personal bool) {
		t.Helper()
		var start service.MCPOAuthStartResult
		if personal {
			start, err = m.StartPersonalOAuth(ctx, f.ws, app.ID, user, dest, false)
		} else {
			start, err = m.StartOAuth(ctx, f.ws, app.ID, user, dest, "settings")
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.CompleteOAuthCallback(ctx, guest, start.State, code, dest); !errors.Is(err, service.ErrMCPOAuthForbidden) {
			t.Fatalf("another member consumed authorization: %v", err)
		}
		if _, err = m.CompleteOAuthCallback(ctx, user, start.State, code, dest); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = m.StartPersonalOAuth(ctx, f.ws, app.ID, guest, dest, true); !errors.Is(err, service.ErrMCPOAuthForbidden) {
		t.Fatalf("guest start: %v", err)
	}
	connect(f.owner, "team", false)
	connect(f.owner, "owner", true)
	connect(peer, "peer", true)
	security := service.NewSecurityService(f.pool, f.q, statusClock)
	if _, err = security.RotateDEK(ctx, f.ws, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	claim := func(actorType string, user uuid.UUID, want, reason string) {
		t.Helper()
		issue := f.createRunIssue(t, "todo")
		id := f.seedRun(t, issue.ID)
		var appUser *uuid.UUID
		if actorType == "member" || actorType == "schedule" {
			appUser = &user
		}
		if actorType == "schedule" {
			actorType = "system"
		}
		if _, err := f.pool.Exec(ctx, `UPDATE runs SET triggered_by_type=$3,triggered_by_id=$4,app_user_id=$5 WHERE workspace_id=$1 AND id=$2`, f.ws, id, actorType, user, appUser); err != nil {
			t.Fatal(err)
		}
		bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
		if err != nil || bundle == nil {
			t.Fatalf("claim: %v", err)
		}
		if want != "" {
			if len(bundle.WorkspaceMCPServers) != 1 || bundle.WorkspaceMCPServers[0].Headers["Authorization"] != "Bearer access-"+want {
				t.Fatal("wrong app credential")
			}
		} else if len(bundle.WorkspaceMCPServers) != 0 {
			t.Fatal("received a disallowed credential")
		}
		if reason != "" {
			if !strings.Contains(bundle.Agent.Instructions, "- remote: ") {
				t.Fatal("missing app in context")
			}
			if reason == "no_member" {
				var notices int
				if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM inbox_items WHERE workspace_id=$1 AND kind='app_connection_required' AND details->>'run_id'=$2`, f.ws, id.String()).Scan(&notices); err != nil || notices != 0 {
					t.Fatalf("run without a member created a notice: %d %v", notices, err)
				}
			}
		}
		if reason != "" && reason != "no_member" {
			var got string
			if err := f.pool.QueryRow(ctx, `SELECT details->>'reason' FROM inbox_items WHERE workspace_id=$1 AND user_id=$2 AND kind='app_connection_required' AND details->>'run_id'=$3`, f.ws, user, id.String()).Scan(&got); err != nil || got != reason {
				t.Fatalf("notice: %s %v", got, err)
			}
		}
		if _, err := f.pool.Exec(ctx, `UPDATE runs SET status='completed' WHERE workspace_id=$1 AND id=$2`, f.ws, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = m.AssignScope(ctx, f.ws, f.agent, app.ID, true, "team"); err != nil {
		t.Fatal(err)
	}
	claim("member", peer, "team", "")
	if _, err = m.AssignScope(ctx, f.ws, f.agent, app.ID, true, "personal"); err != nil {
		t.Fatal(err)
	}
	claim("member", f.owner, "owner", "")
	if _, err := f.pool.Exec(ctx, `UPDATE mcp_personal_connections SET expires_at=$4 WHERE workspace_id=$1 AND mcp_server_id=$2 AND user_id=$3`, f.ws, app.ID, peer, statusClock()); err != nil {
		t.Fatal(err)
	}
	refreshable, err := m.ListApps(ctx, f.ws, peer)
	if err != nil || len(refreshable) != 1 || refreshable[0].NeedsReconnect {
		t.Fatalf("an expired token with a refresh token asked for reconnection: %v", err)
	}
	claim("member", peer, "", "machine")
	if refreshes.Load() != 0 {
		t.Fatal("refreshed a personal account for an ineligible executor")
	}
	if err = m.UpdatePersonalMachine(ctx, f.ws, app.ID, peer, true); err != nil {
		t.Fatal(err)
	}
	claim("member", peer, "renewed-peer", "")
	if refreshes.Load() != 1 {
		t.Fatal("expected one personal token refresh")
	}
	if err = m.DisconnectPersonal(ctx, f.ws, app.ID, peer); err != nil {
		t.Fatal(err)
	}
	claim("member", peer, "", "missing")
	claim("system", uuid.New(), "", "no_member")
	claim("member", f.owner, "owner", "")
	connect(peer, "peer-again", true)
	list, err := m.ListApps(ctx, f.ws, peer)
	if err != nil || len(list) != 1 || !list[0].Connected {
		t.Fatalf("personal connection projection: %v", err)
	}
	projection, err := json.Marshal(list)
	if err != nil || strings.Contains(string(projection), "access-peer") || strings.Contains(string(projection), "refresh-peer") {
		t.Fatal("connection projection exposed credentials")
	}
	if _, err := m.ListApps(ctx, f.ws, guest); !errors.Is(err, service.ErrMCPOAuthForbidden) {
		t.Fatal("guest read apps")
	}
	if _, err := f.pool.Exec(ctx, `UPDATE mcp_personal_connections SET expires_at=$4, refresh_token_enc='' WHERE workspace_id=$1 AND mcp_server_id=$2 AND user_id=$3`, f.ws, app.ID, f.owner, statusClock()); err != nil {
		t.Fatal(err)
	}
	expired, err := m.ListApps(ctx, f.ws, f.owner)
	if err != nil || len(expired) != 1 || !expired[0].NeedsReconnect {
		t.Fatalf("expired connection without a refresh token: %v", err)
	}
	claim("member", f.owner, "", "expired")
	workspaces := service.NewWorkspaceService(f.pool, f.q, statusClock)
	if err := workspaces.RemoveMember(ctx, f.ws, f.owner, peer); err != nil {
		t.Fatal(err)
	}
	var survives bool
	if err := f.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM mcp_personal_connections WHERE workspace_id=$1 AND mcp_server_id=$2 AND user_id=$3)`, f.ws, app.ID, peer).Scan(&survives); err != nil || survives {
		t.Fatal("departed member retained app credentials")
	}
	claim("schedule", peer, "", "")
	if err := m.Delete(ctx, f.ws, app.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM mcp_personal_connections WHERE workspace_id=$1 AND mcp_server_id=$2)`, f.ws, app.ID).Scan(&survives); err != nil || survives {
		t.Fatal("removed app retained connections")
	}
}
