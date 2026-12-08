package handler_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func authRequest(t *testing.T, client *http.Client, server *testutil.Server, method, path, payload, csrf string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	return performAuthRequest(t, client, req, csrf)
}

func performAuthRequest(t *testing.T, client *http.Client, req *http.Request, csrf string) (*http.Response, string) {
	t.Helper()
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
	return loginClientForEmail(t, server, "alice@x.com")
}

func loginClientForEmail(t *testing.T, server *testutil.Server, email string) (*http.Client, string) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/auth/send-code", fmt.Sprintf(`{"email":%q}`, email), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send-code = %d %s", resp.StatusCode, body)
	}
	resp, body = authRequest(t, client, server, http.MethodPost, "/api/auth/verify-code", fmt.Sprintf(`{"email":%q,"code":"888888"}`, email), "")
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
	t.Parallel()
	server := testutil.NewServer(t)
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code",
		`{"email":"alice@x.com"}`, "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"sent":true,"expires_in":600,"dev_code":"888888"}`)
}

func TestSendCodeOmitsDevCodeInProduction(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.Env = "production"
		cfg.DevVerificationCode = ""
	}))
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code",
		`{"email":"alice@x.com"}`, "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"sent":true,"expires_in":600}`)
}

func TestDevelopmentWithoutFixedCodeLogsVerificationCode(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.DevVerificationCode = ""
	}))
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code",
		`{"email":"alice@x.com"}`, "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusOK, `{"sent":true,"expires_in":600}`)
	if !regexp.MustCompile(`email verification code.*\bcode=[0-9]{6}\b`).MatchString(server.Logs.String()) {
		t.Fatal("missing logged verification code")
	}
}

func TestFixedCodeRequiresLoopbackRequestHosts(t *testing.T) {
	t.Parallel()
	const misdirected = `{"error":{"code":"misdirected_request","message":"this development server only answers on a loopback host"}}`
	const sendCode = "/api/auth/send-code"
	for _, tc := range []struct {
		name, host, forwardedHost, path string
		fixed                           bool
		status                          int
	}{
		{"direct", "evil.example", "", sendCode, true, 421},
		{"forwarded", "127.0.0.1:8080", "evil.example", sendCode, true, 421},
		{"IPv4", "127.0.0.1:8080", "", sendCode, true, 200},
		{"localhost", "localhost:3000", "", sendCode, true, 200},
		{"IPv6", "[::1]:3000", "localhost:3000", sendCode, true, 200},
		{"no fixed code", "evil.example", "evil.example", sendCode, false, 200},
		{"health exempt", "evil.example", "evil.example", "/health", true, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
				if !tc.fixed {
					cfg.DevVerificationCode = ""
				}
			}))
			method := http.MethodPost
			if tc.path == "/health" {
				method = http.MethodGet
			}
			req, err := http.NewRequestWithContext(t.Context(), method, server.URL+tc.path, strings.NewReader(`{"email":"alice@x.com"}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Host = tc.host
			req.Header.Set("Content-Type", "application/json")
			if tc.forwardedHost != "" {
				req.Header.Set("X-Forwarded-Host", tc.forwardedHost)
			}
			resp, body := performAuthRequest(t, http.DefaultClient, req, "")
			if tc.status == http.StatusMisdirectedRequest {
				checkJSON(t, resp.StatusCode, resp.Header, body, tc.status, misdirected)
			} else if resp.StatusCode != tc.status {
				t.Fatalf("got %d %s, want %d", resp.StatusCode, body, tc.status)
			}
		})
	}
}

func TestThrottledSendPreservesCode(t *testing.T) {
	t.Parallel()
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

func TestJSONRoutesRequireJSONContentType(t *testing.T) {
	t.Parallel()
	const unsupported = `{"error":{"code":"unsupported_media_type","message":"content type must be application/json"}}`
	server := testutil.NewServer(t)
	for _, route := range []struct {
		method, path, payload string
	}{
		{http.MethodPost, "/api/auth/send-code", `{"email":"alice@x.com"}`},
		{http.MethodPost, "/api/auth/verify-code", `{"email":"alice@x.com","code":"888888"}`},
		{http.MethodPatch, "/api/me", `{"name":"Alice"}`},
	} {
		t.Run(route.path, func(t *testing.T) {
			for _, media := range []struct {
				name, contentType string
				status            int
			}{
				{"text", "text/plain", http.StatusUnsupportedMediaType},
				{"missing", "", http.StatusUnsupportedMediaType},
				{"json_with_charset", "application/json; charset=utf-8", http.StatusOK},
			} {
				t.Run(media.name, func(t *testing.T) {
					client, csrf := http.DefaultClient, ""
					switch route.path {
					case "/api/auth/verify-code":
						sendLoginCode(t, server)
					case "/api/me":
						client, csrf = loginClient(t, server)
					}
					req, err := http.NewRequestWithContext(t.Context(), route.method, server.URL+route.path, strings.NewReader(route.payload))
					if err != nil {
						t.Fatal(err)
					}
					if media.contentType != "" {
						req.Header.Set("Content-Type", media.contentType)
					}
					resp, body := performAuthRequest(t, client, req, csrf)
					if media.status == http.StatusUnsupportedMediaType {
						if resp.StatusCode != media.status || body != unsupported {
							t.Errorf("response = %d %s, want 415 %s", resp.StatusCode, body, unsupported)
						}
						if route.path == "/api/auth/verify-code" && len(resp.Header.Values("Set-Cookie")) != 0 {
							t.Error("verify-code set cookies for an unsupported media type")
						}
					} else if resp.StatusCode != media.status {
						t.Errorf("response = %d %s, want 200", resp.StatusCode, body)
					}
				})
			}
		})
	}
}

func TestAuthRejectsInvalidEmailWithoutWriting(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	const validation = `{"error":{"code":"validation","message":"email must be a valid address","field":"email"}}`
	for _, email := range []string{
		"@x.com", "a@", "a b@x.com", "A <a@x.com>", "a@x.com (comment)", "a\x00@x.com",
		"a@intranet", strings.Repeat("a", 294) + "@x.com",
	} {
		t.Run(email, func(t *testing.T) {
			for route, fields := range map[string]map[string]string{
				"send-code":   {"email": email},
				"verify-code": {"email": email, "code": "888888"},
			} {
				payload, err := json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
				resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/"+route, string(payload), "")
				checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusBadRequest, validation)
			}
			var exists bool
			err := server.Pool.QueryRow(t.Context(), `
				SELECT EXISTS (
					SELECT email FROM verification_codes WHERE convert_to(email, 'UTF8') = $1
					UNION ALL
					SELECT email FROM users WHERE convert_to(email, 'UTF8') = $1
				)
			`, []byte(strings.ToLower(email))).Scan(&exists)
			if err != nil || exists {
				t.Fatalf("invalid email was written = %t, query error = %v", exists, err)
			}
		})
	}
}

func TestAuthResponseShapes(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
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
	user, err := db.New(server.Pool).GetUserByEmail(t.Context(), "alice@x.com")
	if err != nil {
		t.Fatal(err)
	}
	wantUser := map[string]any{"id": user.ID.String(), "email": "alice@x.com", "name": "alice", "about_me": "", "avatar": "", "timezone": nil}
	var verification map[string]any
	wantVerification := map[string]any{"user": wantUser, "is_new": true}
	if err := json.Unmarshal([]byte(body), &verification); err != nil || !reflect.DeepEqual(verification, wantVerification) {
		t.Fatalf("verify-code = %s, want %v", body, wantVerification)
	}

	resp, body = authRequest(t, client, server, http.MethodGet, "/api/me", "", "")
	var me map[string]any
	if err := json.Unmarshal([]byte(body), &me); err != nil || resp.StatusCode != http.StatusOK || !reflect.DeepEqual(me["user"], wantUser) {
		t.Fatalf("GET /api/me = %d %s, want user %v", resp.StatusCode, body, wantUser)
	}
}

func TestVerifySetsBothCookies(t *testing.T) {
	t.Parallel()
	for _, secure := range []bool{false, true} {
		scheme := "http"
		if secure {
			scheme = "https"
		}
		t.Run(scheme, func(t *testing.T) {
			server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
				cfg.AppURL = url.URL{Scheme: scheme, Host: "127.0.0.1:3000"}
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
	t.Parallel()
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
	t.Parallel()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) { cfg.AllowSignup = false }))
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code",
		`{"email":"alice@x.com"}`, "")
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"code":"signup_not_allowed"`) {
		t.Fatalf("send-code = %d %s, want signup_not_allowed", resp.StatusCode, body)
	}
}

func TestVerifyRejectsNewEmailWhenSignupClosed(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) { cfg.AllowSignup = false }))
	q := db.New(server.Pool)
	now := server.Clock.Now()
	_, err := q.CreateVerificationCode(t.Context(), db.CreateVerificationCodeParams{
		Email: "alice@x.com", CodeHash: auth.HashCode("888888"), ExpiresAt: now.Add(time.Minute), CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := verifyLoginCode(t, http.DefaultClient, server)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusUnauthorized,
		`{"error":{"code":"invalid_code","message":"invalid or expired code"}}`)
	if len(resp.Header.Values("Set-Cookie")) != 0 {
		t.Error("verification issued cookies with signup closed")
	}
	if _, err := q.GetUserByEmail(t.Context(), "alice@x.com"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("get user by email error = %v, want no user", err)
	}
}

func TestLogoutWithoutCSRFLeavesSessionWorking(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	client, _ := loginClient(t, server)
	resp, body := authRequest(t, client, server, http.MethodPost, "/api/auth/logout", "", "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusForbidden,
		`{"error":{"code":"csrf","message":"invalid CSRF token"}}`)
	resp, body = authRequest(t, client, server, http.MethodGet, "/api/me", "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me after rejected logout = %d %s", resp.StatusCode, body)
	}
}

func TestLogoutClearsCookies(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	server := testutil.NewServer(t)
	server.Pool.Close()
	resp, body := verifyLoginCode(t, http.DefaultClient, server)
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusInternalServerError,
		`{"error":{"code":"internal","message":"internal error"}}`)
	checkHealth(t, server.URL, http.StatusServiceUnavailable, `{"status":"unavailable"}`)
}

func TestSendCodeIncludesValidationField(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	resp, body := authRequest(t, http.DefaultClient, server, http.MethodPost, "/api/auth/send-code", `{"email":"invalid"}`, "")
	checkJSON(t, resp.StatusCode, resp.Header, body, http.StatusBadRequest,
		`{"error":{"code":"validation","message":"email must be a valid address","field":"email"}}`)
}

func TestJSONBodyReadDeadline(t *testing.T) {
	t.Parallel()
	server := testutil.NewServerWithJSONReadTimeout(t, 100*time.Millisecond)
	client := &http.Client{Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	body, writer := io.Pipe()
	defer writer.Close()
	timer := time.AfterFunc(time.Second, func() { _ = writer.Close() })
	defer timer.Stop()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/auth/send-code", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	go func() {
		_, _ = io.WriteString(writer, `{"email":`)
	}()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("expected the server to stop reading before the client deadline: %v", err)
	}
	payload, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	checkJSON(t, resp.StatusCode, resp.Header, string(payload), 400, `{"error":{"code":"validation","message":"request body read timed out"}}`)
	resp, response := authRequest(t, client, server, "POST", "/api/auth/send-code", `{"email":"after-timeout@example.com"}`, "")
	if resp.StatusCode != 200 {
		t.Fatalf("request after timeout = %d %s", resp.StatusCode, response)
	}
}
