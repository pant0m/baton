package handler_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const fakeOIDCIDToken = "eyJhbGciOiJSUzI1NiJ9.fake-id-token-payload.fake-signature"

func signInWithOIDC(t *testing.T, provider *fakeOIDCProvider, serverURL string) (*http.Client, string) {
	t.Helper()
	client := noRedirectJarClient(t)
	state := provider.authorize(t, getLocation(t, client, serverURL+"/api/auth/oauth/oidc/start"))
	getLocation(t, client, serverURL+"/api/auth/oauth/oidc/callback?code="+fakeOIDCCode+"&state="+url.QueryEscape(state))
	u, _ := url.Parse(serverURL)
	for _, cookie := range client.Jar.Cookies(u) {
		if cookie.Name == "baton_csrf" {
			return client, cookie.Value
		}
	}
	t.Fatal("OIDC sign-in set no CSRF cookie")
	return nil, ""
}

func TestSigningOutOfAnOIDCSessionSignsOutOfTheProvider(t *testing.T) {
	t.Parallel()
	provider := newFakeOIDCProvider(t)
	provider.mu.Lock()
	provider.idToken, provider.endSession = fakeOIDCIDToken, true
	provider.mu.Unlock()
	srv := oidcServer(t, provider.URL)
	countTokens := func() (stored int) {
		t.Helper()
		if err := srv.Pool.QueryRow(t.Context(), "SELECT count(*) FROM user_sessions WHERE oidc_id_token = $1", fakeOIDCIDToken).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		return stored
	}

	client, csrf := signInWithOIDC(t, provider, srv.URL)
	if countTokens() != 1 {
		t.Fatal("the OIDC session did not keep its ID token")
	}
	resp, body := authRequest(t, client, srv, http.MethodGet, "/api/sessions", "", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "id_token") || strings.Contains(body, fakeOIDCIDToken) {
		t.Fatalf("GET /api/sessions = %d %s", resp.StatusCode, body)
	}

	resp, body = authRequest(t, client, srv, http.MethodPost, "/api/auth/logout", "", csrf)
	var out struct {
		EndSessionURL string `json:"end_session_url"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
		t.Fatalf("logout = %d %s", resp.StatusCode, body)
	}
	end, err := url.Parse(out.EndSessionURL)
	if err != nil || end.Scheme+"://"+end.Host+end.Path != provider.URL+"/logout" {
		t.Fatalf("end_session_url = %q", out.EndSessionURL)
	}
	q := end.Query()
	if q.Get("id_token_hint") != fakeOIDCIDToken || q.Get("client_id") != "baton-client" ||
		q.Get("post_logout_redirect_uri") != "http://127.0.0.1:3000/login" || q.Get("realm_hint") != "corp" {
		t.Fatalf("end_session_url query = %v", q)
	}
	if countTokens() != 0 {
		t.Fatal("signing out kept the ID token")
	}
	if resp, _ := authRequest(t, client, srv, http.MethodGet, "/api/me", "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after logout GET /api/me = %d", resp.StatusCode)
	}

	// Revoking the session another way drops its ID token too.
	first, firstCSRF := signInWithOIDC(t, provider, srv.URL)
	signInWithOIDC(t, provider, srv.URL)
	if countTokens() != 2 {
		t.Fatal("two OIDC sessions should keep their ID tokens")
	}
	resp, body = authRequest(t, first, srv, http.MethodPost, "/api/sessions/revoke-others", "", firstCSRF)
	if resp.StatusCode != http.StatusOK || countTokens() != 1 {
		t.Fatalf("revoke others = %d %s, %d ID tokens left", resp.StatusCode, body, countTokens())
	}
	if strings.Contains(srv.Logs.String(), fakeOIDCIDToken) {
		t.Fatal("logs contain the ID token")
	}
}

func TestSigningOutWithoutAProviderSignOutStaysLocal(t *testing.T) {
	t.Parallel()
	provider := newFakeOIDCProvider(t)
	provider.mu.Lock()
	provider.idToken = fakeOIDCIDToken
	provider.mu.Unlock()
	srv := oidcServer(t, provider.URL)
	client, csrf := signInWithOIDC(t, provider, srv.URL)
	resp, body := authRequest(t, client, srv, http.MethodPost, "/api/auth/logout", "", csrf)
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("logout without end_session_endpoint = %d %s", resp.StatusCode, body)
	}

	// An email session signs out locally even when the provider could end its own sessions.
	provider.mu.Lock()
	provider.endSession = true
	provider.mu.Unlock()
	email, emailCSRF := loginClientForEmail(t, srv, "email-member@example.com")
	resp, body = authRequest(t, email, srv, http.MethodPost, "/api/auth/logout", "", emailCSRF)
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("email logout = %d %s", resp.StatusCode, body)
	}
}
