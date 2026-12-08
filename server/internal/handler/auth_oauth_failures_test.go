package handler_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"baton/server/internal/config"
	"baton/server/internal/testutil"
)

const (
	fakeOIDCClientSecret = "fake-oidc-client-secret"
	fakeOIDCAccessToken  = "fake-oidc-access-token"
	fakeOIDCCode         = "fake-oidc-authorization-code"
)

// fakeOIDCProvider demands PKCE and can be told to fail in the ways a real
// provider does.
type fakeOIDCProvider struct {
	*httptest.Server
	mu          sync.Mutex
	challenges  map[string]string
	tokenStatus int
	verified    bool
	email       string
	verifiers   []string
	idToken     string
	endSession  bool
}

func newFakeOIDCProvider(t *testing.T) *fakeOIDCProvider {
	p := &fakeOIDCProvider{challenges: map[string]string{}, verified: true, email: "sso-member@corp.example"}
	p.Server = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.Close)
	return p
}

func (p *fakeOIDCProvider) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		doc := map[string]string{
			"authorization_endpoint": p.URL + "/authorize",
			"token_endpoint":         p.URL + "/token",
			"userinfo_endpoint":      p.URL + "/userinfo",
		}
		if p.endSession {
			doc["end_session_endpoint"] = p.URL + "/logout?realm_hint=corp"
		}
		_ = json.NewEncoder(w).Encode(doc)
	case "/token":
		if p.tokenStatus != 0 {
			w.WriteHeader(p.tokenStatus)
			_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"upstream detail from ` + p.URL + `"}`))
			return
		}
		if err := r.ParseForm(); err != nil || r.FormValue("client_secret") != fakeOIDCClientSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		verifier := r.FormValue("code_verifier")
		p.verifiers = append(p.verifiers, verifier)
		sum := sha256.Sum256([]byte(verifier))
		if r.FormValue("code") != fakeOIDCCode || verifier == "" ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenges[fakeOIDCCode] {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": fakeOIDCAccessToken, "token_type": "Bearer", "id_token": p.idToken})
	case "/userinfo":
		if r.Header.Get("Authorization") != "Bearer "+fakeOIDCAccessToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub": "fake-subject", "email": p.email, "email_verified": p.verified, "name": "SSO Member",
		})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// authorize plays the provider's sign-in page: it records the challenge for
// the code it hands back.
func (p *fakeOIDCProvider) authorize(t *testing.T, location string) string {
	t.Helper()
	u, err := url.Parse(location)
	if err != nil || !strings.HasPrefix(location, p.URL+"/authorize") {
		t.Fatalf("start redirected to %q, want the provider", location)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Has("code_verifier") {
		t.Fatalf("authorize request lacks an S256 challenge or leaks the verifier: %s", u.RawQuery)
	}
	p.mu.Lock()
	p.challenges[fakeOIDCCode] = q.Get("code_challenge")
	p.mu.Unlock()
	return q.Get("state")
}

func oidcServer(t *testing.T, issuer string, edit ...func(*config.Config)) *testutil.Server {
	t.Helper()
	return testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.OIDCIssuerURL = issuer
		cfg.OIDCClientID = "baton-client"
		cfg.OIDCClientSecret = fakeOIDCClientSecret
		cfg.OIDCDisplayName = "Company SSO"
		for _, e := range edit {
			e(cfg)
		}
	}))
}

func noRedirectJarClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return noRedirectClient(jar)
}

func getLocation(t *testing.T, client *http.Client, target string) string {
	t.Helper()
	resp, err := client.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("GET %s = %d, want 302", target, resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

func TestOIDCSignInSendsAPKCEVerifierOnlyToTheTokenEndpoint(t *testing.T) {
	t.Parallel()
	provider := newFakeOIDCProvider(t)
	srv := oidcServer(t, provider.URL)
	client := noRedirectJarClient(t)
	state := provider.authorize(t, getLocation(t, client, srv.URL+"/api/auth/oauth/oidc/start?next=%2Fissues"))
	done := getLocation(t, client, srv.URL+"/api/auth/oauth/oidc/callback?code="+fakeOIDCCode+"&state="+url.QueryEscape(state))
	if done != "http://127.0.0.1:3000/issues" {
		t.Fatalf("callback redirected to %q", done)
	}
	if len(provider.verifiers) != 1 || len(provider.verifiers[0]) < 43 || strings.Contains(done, provider.verifiers[0]) {
		t.Fatalf("token requests carried verifiers %q", provider.verifiers)
	}

	// Each sign-in gets its own challenge.
	other := noRedirectJarClient(t)
	first, _ := url.Parse(getLocation(t, client, srv.URL+"/api/auth/oauth/oidc/start"))
	second, _ := url.Parse(getLocation(t, other, srv.URL+"/api/auth/oauth/oidc/start"))
	if first.Query().Get("code_challenge") == second.Query().Get("code_challenge") {
		t.Fatal("two sign-ins share a PKCE challenge")
	}
}

func TestFailedSignInLandsOnTheSignInPageAndIsLogged(t *testing.T) {
	t.Parallel()
	provider := newFakeOIDCProvider(t)
	srv := oidcServer(t, provider.URL, func(cfg *config.Config) {
		cfg.AllowSignup = false
		cfg.AllowedEmailDomains = []string{"corp.example"}
	})
	login := "http://127.0.0.1:3000/login?error="

	attempt := func(t *testing.T, callbackQuery func(state string) string) string {
		t.Helper()
		client := noRedirectJarClient(t)
		state := provider.authorize(t, getLocation(t, client, srv.URL+"/api/auth/oauth/oidc/start?next=%2Fissues%3Fview%3Dmine"))
		return getLocation(t, client, srv.URL+"/api/auth/oauth/oidc/callback?"+callbackQuery(state))
	}
	withCode := func(state string) string { return "code=" + fakeOIDCCode + "&state=" + url.QueryEscape(state) }
	next := "&next=%2Fissues%3Fview%3Dmine"

	for _, tc := range []struct {
		name, want string
		arrange    func()
		query      func(string) string
	}{
		{"cancelled", login + "cancelled" + next, nil, func(s string) string {
			return "error=access_denied&error_description=" + url.QueryEscape("User cancelled at "+provider.URL) + "&state=" + url.QueryEscape(s)
		}},
		{"provider refused the request", login + "provider_error" + next, nil, func(s string) string {
			return "error=unauthorized_client&state=" + url.QueryEscape(s)
		}},
		{"no code", login + "provider_error" + next, nil, func(s string) string { return "state=" + url.QueryEscape(s) }},
		{"email not verified", login + "email_not_verified" + next, func() { provider.verified = false }, withCode},
		{"sign-up not allowed", login + "signup_not_allowed" + next, func() { provider.email = "outsider@other.example" }, withCode},
		{"wrong client secret", login + "provider_error" + next, func() { provider.tokenStatus = http.StatusUnauthorized }, withCode},
		{"provider down", login + "provider_unavailable" + next, func() { provider.tokenStatus = http.StatusServiceUnavailable }, withCode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider.mu.Lock()
			provider.verified, provider.email, provider.tokenStatus = true, "sso-member@corp.example", 0
			if tc.arrange != nil {
				tc.arrange()
			}
			provider.mu.Unlock()
			if got := attempt(t, tc.query); got != tc.want {
				t.Fatalf("callback redirected to %q, want %q", got, tc.want)
			}
		})
	}

	client := noRedirectJarClient(t)
	getLocation(t, client, srv.URL+"/api/auth/oauth/oidc/start?next=%2Fissues")
	if got := getLocation(t, client, srv.URL+"/api/auth/oauth/oidc/callback?code=x&state=tampered"); got != login+"state_invalid" {
		t.Fatalf("tampered state redirected to %q", got)
	}

	logs := srv.Logs.String()
	for _, want := range []string{
		"provider=oidc reason=cancelled", "provider=oidc reason=email_not_verified", "provider=oidc reason=signup_not_allowed",
		"provider=oidc reason=provider_error upstream_status=401", "provider=oidc reason=provider_unavailable upstream_status=503",
		"provider=oidc reason=state_invalid", "provider_error_code=unauthorized_client",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs lack %q:\n%s", want, logs)
		}
	}
	for _, secret := range []string{fakeOIDCCode, fakeOIDCClientSecret, fakeOIDCAccessToken, "upstream detail", "User cancelled", "state=ey"} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs contain %q", secret)
		}
	}
}

func TestFailedSignInStartLandsOnTheSignInPage(t *testing.T) {
	t.Parallel()
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	srv := oidcServer(t, down.URL)
	client := noRedirectJarClient(t)
	got := getLocation(t, client, srv.URL+"/api/auth/oauth/oidc/start?next=%2Fissues")
	if got != "http://127.0.0.1:3000/login?error=provider_unavailable&next=%2Fissues" {
		t.Fatalf("start redirected to %q", got)
	}
	if got := getLocation(t, client, srv.URL+"/api/auth/oauth/github/start"); got != "http://127.0.0.1:3000/login?error=not_configured" {
		t.Fatalf("unconfigured provider redirected to %q", got)
	}
	logs := srv.Logs.String()
	if !strings.Contains(logs, "provider=oidc reason=provider_unavailable") || !strings.Contains(logs, "provider=github reason=not_configured") {
		t.Fatalf("logs:\n%s", logs)
	}
}

func TestFailedGitHubSignInIsLoggedWithTheUpstreamStatus(t *testing.T) {
	t.Parallel()
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(github.Close)
	srv := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.GitHubClientID, cfg.GitHubClientSecret = "gh-client", "gh-secret-value"
		cfg.GitHubBaseURL, cfg.GitHubAPIURL = github.URL, github.URL
	}))
	client := noRedirectJarClient(t)
	start, _ := url.Parse(getLocation(t, client, srv.URL+"/api/auth/oauth/github/start"))
	if start.Query().Has("code_challenge") {
		t.Fatal("GitHub sign-in sent a PKCE challenge")
	}
	got := getLocation(t, client, srv.URL+"/api/auth/oauth/github/callback?code=gh-code-value&state="+url.QueryEscape(start.Query().Get("state")))
	if got != "http://127.0.0.1:3000/login?error=provider_unavailable" {
		t.Fatalf("callback redirected to %q", got)
	}
	logs := srv.Logs.String()
	if !strings.Contains(logs, "provider=github reason=provider_unavailable upstream_status=502") ||
		strings.Contains(logs, "gh-code-value") || strings.Contains(logs, "gh-secret-value") {
		t.Fatalf("logs:\n%s", logs)
	}
}
