package handler_test

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"strings"
	"testing"
	"time"

	"baton/server/internal/config"
	"baton/server/internal/testutil"
)

func authRequest(t *testing.T, client *http.Client, server *testutil.Server, method, path, payload, csrf string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

func sendLoginCode(t *testing.T, server *testutil.Server) {
	t.Helper()
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code", `{"email":"alice@x.com"}`, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send-code = %d %s", resp.StatusCode, body)
	}
}

func verifyLoginCode(t *testing.T, client *http.Client, server *testutil.Server) (*http.Response, string) {
	t.Helper()
	return authRequest(t, client, server, http.MethodPost, "/api/auth/verify-code", `{"email":"alice@x.com","code":"888888"}`, "")
}

func loginClient(t *testing.T, server *testutil.Server) (*http.Client, string) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	sendLoginCode(t, server)
	resp, body := verifyLoginCode(t, client, server)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("verify-code = %d %s", resp.StatusCode, body)
	}
	for _, cookie := range resp.Cookies() {
		if cookie.Name == "baton_csrf" && cookie.Value != "" {
			return client, cookie.Value
		}
	}
	t.Fatal("missing CSRF cookie")
	return nil, ""
}

func TestSendCodeReturnsDevCodeInDevelopment(t *testing.T) {
	server := testutil.NewServer(t)
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code",
		`{"email":"alice@x.com"}`, "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"sent":true,"expires_in":600,"dev_code":"888888"}`)
}

func TestSendCodeOmitsDevCodeInProduction(t *testing.T) {
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.Env = "production"
		cfg.DevVerificationCode = ""
	}))
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code",
		`{"email":"alice@x.com"}`, "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"sent":true,"expires_in":600}`)
}

func TestThrottledSendPreservesCode(t *testing.T) {
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.DevVerificationCode = ""
	}))
	sendLoginCode(t, server)
	match := regexp.MustCompile(`\bcode=([0-9]{6})\b`).FindStringSubmatch(server.Logs.String())
	if match == nil {
		t.Fatal("missing logged verification code")
	}

	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code",
		`{"email":"alice@x.com"}`, "")
	const expected = `{"error":{"code":"rate_limited","message":"too many codes requested, try again later"}}`
	if resp.StatusCode != http.StatusTooManyRequests || body != expected {
		t.Fatalf("send-code = %d %s, want 429 %s", resp.StatusCode, body, expected)
	}
	if header := resp.Header.Get("Retry-After"); header != "60" {
		t.Errorf("Retry-After = %q, want 60", header)
	}

	resp, body = authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/verify-code",
		`{"email":"alice@x.com","code":"`+match[1]+`"}`, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("verify-code = %d %s, want 200", resp.StatusCode, body)
	}
}

func TestVerifySetsBothCookies(t *testing.T) {
	for _, secure := range []bool{false, true} {
		name, appURL := "http", "http://example.test"
		if secure {
			name, appURL = "https", "https://example.test"
		}
		t.Run(name, func(t *testing.T) {
			server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
				cfg.AppURL = appURL
				cfg.AuthTokenTTL = 2 * time.Hour
			}))
			sendLoginCode(t, server)
			resp, body := verifyLoginCode(t, http.DefaultClient, server)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("verify-code = %d %s", resp.StatusCode, body)
			}
			cookies := make(map[string]*http.Cookie)
			for _, cookie := range resp.Cookies() {
				cookies[cookie.Name] = cookie
				if cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure != secure || cookie.MaxAge != 7200 {
					t.Errorf("unexpected %s cookie attributes", cookie.Name)
				}
				if strings.Contains(server.Logs.String(), cookie.Value) {
					t.Errorf("%s cookie value appeared in logs", cookie.Name)
				}
			}
			session, csrf := cookies["baton_session"], cookies["baton_csrf"]
			if len(cookies) != 2 || session == nil || csrf == nil {
				t.Fatal("expected both auth cookies")
			}
			if !session.HttpOnly || csrf.HttpOnly || session.Value == "" {
				t.Fatal("unexpected HttpOnly flags or empty session")
			}
			raw, err := hex.DecodeString(csrf.Value)
			if err != nil || len(raw) != 32 {
				t.Fatal("CSRF value must be 32 hex-encoded bytes")
			}
		})
	}
}

func TestVerifyFailuresAreIdentical(t *testing.T) {
	const wrong = `{"email":"alice@x.com","code":"000000"}`
	const expected = `{"error":{"code":"invalid_code","message":"invalid or expired code"}}`
	for _, state := range []string{"wrong", "expired", "consumed", "locked", "missing"} {
		t.Run(state, func(t *testing.T) {
			server := testutil.NewServer(t)
			if state != "missing" {
				sendLoginCode(t, server)
			}
			switch state {
			case "expired":
				server.Clock.Advance(11 * time.Minute)
			case "consumed":
				resp, body := verifyLoginCode(t, http.DefaultClient, server)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("first verify-code = %d %s", resp.StatusCode, body)
				}
			case "locked":
				for range 5 {
					resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/verify-code", wrong, "")
					checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusUnauthorized, expected)
				}
			}
			payload := `{"email":"alice@x.com","code":"888888"}`
			if state == "wrong" {
				payload = wrong
			}
			resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/verify-code", payload, "")
			checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusUnauthorized, expected)
			if body != expected || len(resp.Cookies()) != 0 {
				t.Fatal("verification failure response differed from expected bytes or set cookies")
			}
		})
	}
}

func TestSignupNotAllowedIs403(t *testing.T) {
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) { cfg.AllowSignup = false }))
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code",
		`{"email":"alice@x.com"}`, "")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"code":"signup_not_allowed"`) {
		t.Fatalf("send-code = %d %s, want signup_not_allowed", resp.StatusCode, body)
	}
}

func TestLogoutClearsCookies(t *testing.T) {
	server := testutil.NewServer(t)
	client, csrf := loginClient(t, server)
	server.Clock.Advance(400 * time.Hour)
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/auth/logout", "", csrf)
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("logout = %d %s, want 204 with empty body", resp.StatusCode, body)
	}
	deleted := make(map[string]bool)
	for _, cookie := range resp.Cookies() {
		deleted[cookie.Name] = cookie.MaxAge < 0 && cookie.Value == "" && cookie.Path == "/"
	}
	if len(resp.Cookies()) != 2 || !deleted["baton_session"] || !deleted["baton_csrf"] {
		t.Fatal("logout did not clear both cookies")
	}
	resp, body = authRequest(t, client, server, http.MethodGet, "/api/me", "", "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusUnauthorized, `{"error":{"code":"unauthorized","message":"unauthorized"}}`)
}

func TestMeListsNoWorkspacesForNewUser(t *testing.T) {
	server := testutil.NewServer(t)
	client, _ := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodGet, "/api/me", "", "")
	var data struct {
		Workspaces json.RawMessage
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil || resp.StatusCode != http.StatusOK || string(data.Workspaces) != "[]" {
		t.Fatalf("GET /api/me = %d %s, want empty workspaces array", resp.StatusCode, body)
	}
}

func TestVerifyWhenDatabaseIsDownIs500WithErrorShape(t *testing.T) {
	server := testutil.NewServer(t)
	server.Pool.Close()
	resp, body := verifyLoginCode(t, http.DefaultClient, server)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusInternalServerError,
		`{"error":{"code":"internal","message":"internal error"}}`)
	checkHealth(t, server.URL, http.StatusServiceUnavailable, `{"status":"unavailable"}`)
}

func TestSendCodeIncludesValidationField(t *testing.T) {
	server := testutil.NewServer(t)
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code", `{"email":"invalid"}`, "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusBadRequest,
		`{"error":{"code":"validation","message":"email must contain @","field":"email"}}`)
}
