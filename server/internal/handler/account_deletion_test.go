package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/testutil"
)

func TestAccountDeletionRefusesTokens(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	for _, endpoint := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/me/deletion/preflight", ""},
		{http.MethodPost, "/api/me/deletion/code", `{"email":"alice@x.com"}`},
		{http.MethodPost, "/api/me/deletion", `{"email":"alice@x.com","code":"888888","workspace_ids_to_delete":[]}`},
	} {
		for name, token := range map[string]string{"personal access token": f.pat, "run token": f.bundle.RunToken} {
			resp, body := f.bearer(t, token, endpoint.method, endpoint.path, endpoint.body)
			assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
			if t.Failed() {
				t.Fatalf("%s %s with a %s", endpoint.method, endpoint.path, name)
			}
		}
	}
	resp, body := authRequest(t, f.client, f.server, http.MethodGet, "/api/me", "", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"email":"alice@x.com"`) {
		t.Fatalf("account after refused requests = %d %s", resp.StatusCode, body)
	}
}

func meUserID(t *testing.T, server *testutil.Server, client *http.Client) uuid.UUID {
	t.Helper()
	resp, body := authRequest(t, client, server, http.MethodGet, "/api/me", "", "")
	var me struct {
		User struct{ ID uuid.UUID }
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &me) != nil {
		t.Fatalf("GET /api/me = %d %s", resp.StatusCode, body)
	}
	return me.User.ID
}

func createNamedWorkspace(t *testing.T, server *testutil.Server, client *http.Client, csrf, slug string) uuid.UUID {
	t.Helper()
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/workspaces", fmt.Sprintf(`{"name":%q,"slug":%q}`, slug, slug), csrf)
	var created struct{ ID uuid.UUID }
	if resp.StatusCode != http.StatusCreated || json.Unmarshal([]byte(body), &created) != nil {
		t.Fatalf("create workspace %s = %d %s", slug, resp.StatusCode, body)
	}
	return created.ID
}

func TestAccountDeletionEndpoints(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	alice, aliceCSRF := loginClient(t, server)
	aliceID := meUserID(t, server, alice)
	team := createNamedWorkspace(t, server, alice, aliceCSRF, "team-space")
	bob, _ := loginClientForEmail(t, server, "bob@x.com")
	bobID := meUserID(t, server, bob)
	testutil.AddWorkspaceMember(t, server.Pool, team, bobID, "member")

	resp, body := authRequest(t, alice, server, http.MethodGet, "/api/me/deletion/preflight", "", "")
	want := fmt.Sprintf(`{"email":"alice@x.com","can_delete":false,"blockers":[{"kind":"sole_owner","workspace":{"id":%q,"name":"team-space","slug":"team-space","role":"owner","member_count":2}}],"workspaces_to_delete":[],"workspaces_to_leave":[]}`, team)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, want)
	resp, body = authRequest(t, alice, server, http.MethodPost, "/api/me/deletion/code", `{"email":"alice@x.com"}`, aliceCSRF)
	assertStatusError(t, resp, body, http.StatusConflict, "sole_owner", "")

	resp, body = workspaceResourceRequest(t, alice, server, team, aliceCSRF, http.MethodPatch, "/api/members/"+bobID.String(), `{"role":"owner"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("promote bob = %d %s", resp.StatusCode, body)
	}
	solo := createNamedWorkspace(t, server, alice, aliceCSRF, "solo-space")
	resp, body = authRequest(t, alice, server, http.MethodGet, "/api/me/deletion/preflight", "", "")
	want = fmt.Sprintf(`{"email":"alice@x.com","can_delete":true,"blockers":[],"workspaces_to_delete":[{"id":%q,"name":"solo-space","slug":"solo-space","role":"owner","member_count":1}],"workspaces_to_leave":[{"id":%q,"name":"team-space","slug":"team-space","role":"owner","member_count":2}]}`, solo, team)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, want)

	for _, tc := range []struct{ body, field string }{
		{`{"email":"bob@x.com"}`, "email"},
		{`{"email":"alice@x.com","extra":true}`, "email"},
		{`[]`, "email"},
	} {
		resp, body = authRequest(t, alice, server, http.MethodPost, "/api/me/deletion/code", tc.body, aliceCSRF)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
	resp, body = authRequest(t, alice, server, http.MethodPost, "/api/me/deletion/code", `{"email":" Alice@X.com "}`, aliceCSRF)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"sent":true,"expires_in":600,"dev_code":"888888"}`)
	resp, body = authRequest(t, alice, server, http.MethodPost, "/api/me/deletion/code", `{"email":"alice@x.com"}`, aliceCSRF)
	assertStatusError(t, resp, body, http.StatusTooManyRequests, "rate_limited", "")
	if got := resp.Header.Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q, want 60", got)
	}

	deletion := func(email, code string, ids ...string) (*http.Response, string) {
		payload, err := json.Marshal(map[string]any{"email": email, "code": code, "workspace_ids_to_delete": append([]string{}, ids...)})
		if err != nil {
			t.Fatal(err)
		}
		return authRequest(t, alice, server, http.MethodPost, "/api/me/deletion", string(payload), aliceCSRF)
	}
	for _, tc := range []struct {
		name, email, code string
		ids               []string
		status            int
		code409, field    string
	}{
		{"malformed workspace ID", "alice@x.com", "888888", []string{"not-a-workspace"}, http.StatusBadRequest, "validation", "workspace_ids_to_delete"},
		{"nil workspace ID", "alice@x.com", "888888", []string{uuid.Nil.String()}, http.StatusBadRequest, "validation", "workspace_ids_to_delete"},
		{"other email", "bob@x.com", "888888", []string{solo.String()}, http.StatusBadRequest, "validation", "email"},
		{"wrong code", "alice@x.com", "123456", []string{solo.String()}, http.StatusBadRequest, "validation", "code"},
		{"missing confirmation", "alice@x.com", "888888", nil, http.StatusConflict, "account_deletion_changed", ""},
		{"extra confirmation", "alice@x.com", "888888", []string{solo.String(), team.String()}, http.StatusConflict, "account_deletion_changed", ""},
	} {
		resp, body = deletion(tc.email, tc.code, tc.ids...)
		assertStatusError(t, resp, body, tc.status, tc.code409, tc.field)
		if t.Failed() {
			t.Fatalf("%s: unexpected response", tc.name)
		}
	}
	resp, body = authRequest(t, alice, server, http.MethodPost, "/api/me/deletion",
		`{"email":"alice@x.com","code":"888888","workspace_ids_to_delete":[],"keep":true}`, aliceCSRF)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "code")

	serverURL, _ := url.Parse(server.URL)
	var session *http.Cookie
	for _, cookie := range alice.Jar.Cookies(serverURL) {
		if cookie.Name == "baton_session" {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("missing session cookie")
	}
	resp, body = deletion("alice@x.com", "888888", solo.String())
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"deleted":true}`)
	cleared := map[string]bool{}
	for _, cookie := range resp.Cookies() {
		cleared[cookie.Name] = cookie.MaxAge < 0 && cookie.Value == ""
	}
	if !cleared["baton_session"] || !cleared["baton_csrf"] {
		t.Fatalf("deletion did not clear the auth cookies: %v", resp.Header.Values("Set-Cookie"))
	}

	// The old session is revoked even when replayed.
	replayJar, _ := cookiejar.New(nil)
	replayJar.SetCookies(serverURL, []*http.Cookie{session})
	resp, body = authRequest(t, &http.Client{Jar: replayJar}, server, http.MethodGet, "/api/me", "", "")
	assertStatusError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")

	// Bob keeps the team workspace; Alice is no longer a member of it.
	resp, body = workspaceResourceRequest(t, bob, server, team, "", http.MethodGet, "/api/members", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(body, aliceID.String()) || !strings.Contains(body, bobID.String()) {
		t.Fatalf("team members after deletion = %d %s", resp.StatusCode, body)
	}
	var soloDeleted bool
	if err := server.Pool.QueryRow(t.Context(), "SELECT deleted_at IS NOT NULL FROM workspaces WHERE id = $1", solo).Scan(&soloDeleted); err != nil || !soloDeleted {
		t.Fatalf("solo workspace deleted = %v, %v", soloDeleted, err)
	}

	// The address can sign up again as a new account.
	again, _ := loginClientForEmail(t, server, "alice@x.com")
	if newID := meUserID(t, server, again); newID == aliceID {
		t.Fatal("signing in again reused the deleted account")
	}
}

// A session or token created while the account was being deleted can survive
// the deletion transaction; authentication still refuses the deleted account.
func TestAuthenticationRefusesDeletedAccounts(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	token := createAccessToken(t, server, client, csrf, tokenPayload)
	if _, err := server.Pool.Exec(t.Context(), "UPDATE users SET deleted_at = now() WHERE email = 'alice@x.com'"); err != nil {
		t.Fatal(err)
	}
	resp, body := authRequest(t, client, server, http.MethodGet, "/api/me", "", "")
	assertStatusError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
	resp, body = bearerRequest(t, server, http.MethodGet, "/api/me", token.Token, "")
	assertStatusError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
}
