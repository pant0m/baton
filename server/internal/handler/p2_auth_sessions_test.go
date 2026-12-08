package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"baton/server/internal/config"
	"baton/server/internal/testutil"
)

func noRedirectClient(jar http.CookieJar) *http.Client {
	return &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func TestOAuthProvidersGitHubAndOIDCFlowsWithSignupEnforcement(t *testing.T) {
	t.Parallel()
	// Mock GitHub OAuth & API server.
	ghServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			if err := r.ParseForm(); err != nil || r.FormValue("code") != "gh-code-ok" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"gho_mock_token"}`))
		case "/user":
			if r.Header.Get("Authorization") != "Bearer gho_mock_token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":987654,"login":"octoalice","name":"Alice Octocat"}`))
		case "/user/emails":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"email":"unverified@example.com","primary":false,"verified":false},{"email":"alice@corp.example","primary":true,"verified":true}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghServer.Close()

	// Mock OIDC Discovery + Token + UserInfo server.
	var oidcURL string
	oidcEmail := "sso-bob@corp.example"
	oidcVerified := true
	oidcOmitVerified := false
	oidcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"authorization_endpoint": oidcURL + "/authorize",
				"token_endpoint":         oidcURL + "/token",
				"userinfo_endpoint":      oidcURL + "/userinfo",
			})
		case "/token":
			if err := r.ParseForm(); err != nil || r.FormValue("code") != "oidc-code-ok" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"oidc_mock_token"}`))
		case "/userinfo":
			info := map[string]any{
				"sub":            "oidc-sub-42",
				"email":          oidcEmail,
				"email_verified": oidcVerified,
				"name":           "Bob SSO",
			}
			if oidcOmitVerified {
				delete(info, "email_verified")
			}
			_ = json.NewEncoder(w).Encode(info)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer oidcServer.Close()
	oidcURL = oidcServer.URL

	// 1. Default server with no OAuth providers configured.
	defaultSrv := testutil.NewServer(t)
	resp, body := authRequest(t, http.DefaultClient, defaultSrv, http.MethodGet, "/api/auth/providers", "", "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"email_code":true,"providers":[]}`)

	// 2. Configured server with GitHub + OIDC and domain allowlist "@corp.example".
	srv := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.GitHubClientID = "gh-client-id"
		cfg.GitHubClientSecret = "gh-client-secret"
		cfg.GitHubBaseURL = ghServer.URL
		cfg.GitHubAPIURL = ghServer.URL
		cfg.OIDCIssuerURL = oidcServer.URL
		cfg.OIDCClientID = "oidc-client-id"
		cfg.OIDCClientSecret = "oidc-client-secret"
		cfg.OIDCDisplayName = "Okta SSO"
		cfg.AllowSignup = false
		cfg.AllowedEmailDomains = []string{"corp.example"}
	}))

	resp, body = authRequest(t, http.DefaultClient, srv, http.MethodGet, "/api/auth/providers", "", "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK,
		`{"email_code":true,"providers":[{"id":"github","name":"GitHub"},{"id":"oidc","name":"Okta SSO"}]}`)

	// 3. GitHub OAuth flow end-to-end.
	ghJar, _ := cookiejar.New(nil)
	ghClient := noRedirectClient(ghJar)
	startResp, err := ghClient.Get(srv.URL + "/api/auth/oauth/github/start")
	if err != nil {
		t.Fatal(err)
	}
	startResp.Body.Close()
	if startResp.StatusCode != http.StatusFound {
		t.Fatalf("github start status = %d, want 302", startResp.StatusCode)
	}
	loc, err := url.Parse(startResp.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), ghServer.URL+"/login/oauth/authorize") {
		t.Fatalf("unexpected github redirect location: %q", startResp.Header.Get("Location"))
	}
	state := loc.Query().Get("state")
	if state == "" {
		t.Fatal("missing OAuth state parameter")
	}

	// A tampered state lands on the sign-in page.
	badResp, err := ghClient.Get(srv.URL + "/api/auth/oauth/github/callback?code=gh-code-ok&state=tampered")
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusFound || badResp.Header.Get("Location") != "http://127.0.0.1:3000/login?error=state_invalid" {
		t.Fatalf("tampered state = %d %q", badResp.StatusCode, badResp.Header.Get("Location"))
	}

	// Re-start to get fresh state cookie and complete callback.
	startResp, err = ghClient.Get(srv.URL + "/api/auth/oauth/github/start")
	if err != nil {
		t.Fatal(err)
	}
	startResp.Body.Close()
	loc, _ = url.Parse(startResp.Header.Get("Location"))
	state = loc.Query().Get("state")

	cbResp, err := ghClient.Get(srv.URL + "/api/auth/oauth/github/callback?code=gh-code-ok&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatal(err)
	}
	cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusFound || cbResp.Header.Get("Location") != "http://127.0.0.1:3000/" {
		t.Fatalf("github callback = %d Location=%q", cbResp.StatusCode, cbResp.Header.Get("Location"))
	}

	meResp, meBody := authRequest(t, ghClient, srv, http.MethodGet, "/api/me", "", "")
	if meResp.StatusCode != http.StatusOK || !strings.Contains(meBody, `"email":"alice@corp.example"`) || !strings.Contains(meBody, `"name":"Alice Octocat"`) {
		t.Fatalf("GET /api/me after GitHub login = %d %s", meResp.StatusCode, meBody)
	}

	// Verify session auth_method is "github".
	sessResp, sessBody := authRequest(t, ghClient, srv, http.MethodGet, "/api/sessions", "", "")
	if sessResp.StatusCode != http.StatusOK || !strings.Contains(sessBody, `"auth_method":"github"`) || !strings.Contains(sessBody, `"current":true`) {
		t.Fatalf("GET /api/sessions after GitHub login = %d %s", sessResp.StatusCode, sessBody)
	}

	// 4. OIDC flow: a disallowed email domain is refused; an allowed domain succeeds.
	oidcEmail = "outsider@other.org"
	oidcJar, _ := cookiejar.New(nil)
	oidcClient := noRedirectClient(oidcJar)
	sResp, _ := oidcClient.Get(srv.URL + "/api/auth/oauth/oidc/start")
	sResp.Body.Close()
	oLoc, _ := url.Parse(sResp.Header.Get("Location"))
	oState := oLoc.Query().Get("state")

	deniedResp, _ := oidcClient.Get(srv.URL + "/api/auth/oauth/oidc/callback?code=oidc-code-ok&state=" + url.QueryEscape(oState))
	deniedResp.Body.Close()
	if deniedResp.Header.Get("Location") != "http://127.0.0.1:3000/login?error=signup_not_allowed" {
		t.Fatalf("disallowed OIDC signup = %d %q", deniedResp.StatusCode, deniedResp.Header.Get("Location"))
	}

	// An email the provider does not say it verified does not sign anyone in: neither a false claim nor a missing one.
	oidcEmail = "sso-bob@corp.example"
	for _, unverified := range []func(){func() { oidcVerified = false }, func() { oidcOmitVerified = true }} {
		unverified()
		sResp, _ = oidcClient.Get(srv.URL + "/api/auth/oauth/oidc/start")
		sResp.Body.Close()
		oLoc, _ = url.Parse(sResp.Header.Get("Location"))
		unverifiedResp, _ := oidcClient.Get(srv.URL + "/api/auth/oauth/oidc/callback?code=oidc-code-ok&state=" + url.QueryEscape(oLoc.Query().Get("state")))
		unverifiedResp.Body.Close()
		if unverifiedResp.Header.Get("Location") != "http://127.0.0.1:3000/login?error=email_not_verified" {
			t.Fatalf("OIDC callback with an unverified email (claim omitted: %v) = %d %q", oidcOmitVerified, unverifiedResp.StatusCode, unverifiedResp.Header.Get("Location"))
		}
		oidcVerified, oidcOmitVerified = true, false
	}

	sResp, _ = oidcClient.Get(srv.URL + "/api/auth/oauth/oidc/start")
	sResp.Body.Close()
	oLoc, _ = url.Parse(sResp.Header.Get("Location"))
	oState = oLoc.Query().Get("state")

	okResp, err := oidcClient.Get(srv.URL + "/api/auth/oauth/oidc/callback?code=oidc-code-ok&state=" + url.QueryEscape(oState))
	if err != nil {
		t.Fatal(err)
	}
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusFound {
		t.Fatalf("OIDC callback status = %d, want 302", okResp.StatusCode)
	}
	meResp, meBody = authRequest(t, oidcClient, srv, http.MethodGet, "/api/me", "", "")
	if meResp.StatusCode != http.StatusOK || !strings.Contains(meBody, `"email":"sso-bob@corp.example"`) {
		t.Fatalf("GET /api/me after OIDC login = %d %s", meResp.StatusCode, meBody)
	}
}

func TestStatefulUserSessionsListRevokeRevokeOthersAndLogoutRevocation(t *testing.T) {
	t.Parallel()
	srv := testutil.NewServer(t)

	// Sign in on 3 distinct device clients for alice@x.com.
	clientA, csrfA := loginClient(t, srv)
	clientB, _ := loginClient(t, srv)
	clientC, _ := loginClient(t, srv)

	// Capture clientA's raw cookie to test replay after logout later.
	u, _ := url.Parse(srv.URL)
	var rawCookieA *http.Cookie
	for _, c := range clientA.Jar.Cookies(u) {
		if c.Name == "baton_session" {
			cp := *c
			rawCookieA = &cp
		}
	}

	// PAT cannot access /api/sessions (RequireSession).
	tokResp, tokBody := authRequest(t, clientA, srv, http.MethodPost, "/api/tokens", `{"name":"cli"}`, csrfA)
	if tokResp.StatusCode != http.StatusCreated {
		t.Fatalf("create token = %d %s", tokResp.StatusCode, tokBody)
	}
	var createdTok struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal([]byte(tokBody), &createdTok)
	patReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/sessions", nil)
	patReq.Header.Set("Authorization", "Bearer "+createdTok.Token)
	patResp, patBody := performAuthRequest(t, http.DefaultClient, patReq, "")
	if patResp.StatusCode != http.StatusForbidden || !strings.Contains(patBody, `"code":"session_required"`) {
		t.Fatalf("PAT GET /api/sessions = %d %s, want 403 session_required", patResp.StatusCode, patBody)
	}

	// List sessions from clientA -> 3 sessions, exactly 1 current.
	resp, body := authRequest(t, clientA, srv, http.MethodGet, "/api/sessions", "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/sessions = %d %s", resp.StatusCode, body)
	}
	var listed struct {
		Sessions []struct {
			ID         string `json:"id"`
			AuthMethod string `json:"auth_method"`
			Current    bool   `json:"current"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(body), &listed); err != nil || len(listed.Sessions) != 3 {
		t.Fatalf("expected 3 active sessions, got %s (err=%v)", body, err)
	}
	var otherID string
	currentCount := 0
	for _, s := range listed.Sessions {
		if s.Current {
			currentCount++
		} else if otherID == "" {
			otherID = s.ID
		}
	}
	if currentCount != 1 || otherID == "" {
		t.Fatalf("unexpected current flags in %+v", listed.Sessions)
	}

	// Malformed UUID on DELETE /api/sessions/{id} returns 400 validation.
	badDelResp, badDelBody := authRequest(t, clientA, srv, http.MethodDelete, "/api/sessions/not-a-uuid", "", csrfA)
	assertStatusError(t, badDelResp, badDelBody, http.StatusBadRequest, "validation", "id")

	// Revoke one specific other session -> 204, and only 2 sessions remain.
	delResp, delBody := authRequest(t, clientA, srv, http.MethodDelete, "/api/sessions/"+otherID, "", csrfA)
	if delResp.StatusCode != http.StatusNoContent || delBody != "" {
		t.Fatalf("DELETE /api/sessions/%s = %d %s", otherID, delResp.StatusCode, delBody)
	}

	// Revoke remaining other sessions via POST /api/sessions/revoke-others -> {"revoked": 1}.
	revOthersResp, revOthersBody := authRequest(t, clientA, srv, http.MethodPost, "/api/sessions/revoke-others", "", csrfA)
	checkJSON(t, revOthersResp.StatusCode, revOthersResp.Header, revOthersBody, http.StatusOK, `{"revoked":1}`)

	// Both clientB and clientC are now immediately unauthorized!
	for i, devClient := range []*http.Client{clientB, clientC} {
		rB, bB := authRequest(t, devClient, srv, http.MethodGet, "/api/me", "", "")
		if rB.StatusCode != http.StatusUnauthorized {
			t.Fatalf("revoked device %d GET /api/me = %d %s, want 401", i, rB.StatusCode, bB)
		}
	}

	// clientA is still authenticated.
	rA, _ := authRequest(t, clientA, srv, http.MethodGet, "/api/me", "", "")
	if rA.StatusCode != http.StatusOK {
		t.Fatalf("current session clientA should remain active, got %d", rA.StatusCode)
	}

	// Logout on clientA revokes its DB session row so replaying captured rawCookieA fails with 401!
	logoutResp, _ := authRequest(t, clientA, srv, http.MethodPost, "/api/auth/logout", "", csrfA)
	if logoutResp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout = %d", logoutResp.StatusCode)
	}
	replayReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/me", nil)
	replayReq.AddCookie(rawCookieA)
	replayResp, replayBody := performAuthRequest(t, http.DefaultClient, replayReq, "")
	if replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replayed cookie after logout = %d %s, want 401", replayResp.StatusCode, replayBody)
	}
}
