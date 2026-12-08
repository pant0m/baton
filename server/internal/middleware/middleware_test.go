package middleware_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

var secret = []byte("0123456789abcdef0123456789abcdef")

func request(t *testing.T, server *testutil.Server, method, path, body, csrf string, cookies ...*http.Cookie) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(data)
}

func login(t *testing.T, server *testutil.Server) []*http.Cookie {
	t.Helper()
	resp, body := request(t, server, http.MethodPost, "/api/auth/send-code", `{"email":"alice@x.com"}`, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send-code = %d %s", resp.StatusCode, body)
	}
	resp, body = request(t, server, http.MethodPost, "/api/auth/verify-code", `{"email":"alice@x.com","code":"888888"}`, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("verify-code = %d %s", resp.StatusCode, body)
	}
	return resp.Cookies()
}

func requireCookie(t *testing.T, cookies []*http.Cookie, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	t.Fatalf("missing %s cookie", name)
	return nil
}

func TestSessionIsReissuedPastHalfLife(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.JWTSecret = secret
		cfg.AuthTokenTTL = 720 * time.Hour
	}))
	start := server.Clock.Now()
	cookies := login(t, server)
	session := requireCookie(t, cookies, "baton_session")
	server.Clock.Advance(100 * time.Hour)
	resp, body := request(t, server, http.MethodGet, "/api/me", "", "", cookies...)
	if resp.StatusCode != http.StatusOK || len(resp.Cookies()) != 0 {
		t.Fatalf("at +100h got %d %s and %d cookies", resp.StatusCode, body, len(resp.Cookies()))
	}
	server.Clock.Advance(300 * time.Hour)
	resp, body = request(t, server, http.MethodGet, "/api/me", "", "", cookies...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("at +400h got %d %s", resp.StatusCode, body)
	}
	renewed := requireCookie(t, resp.Cookies(), "baton_session")
	oldID, _, err := auth.ParseSession(secret, session.Value, server.Clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	newID, expiry, err := auth.ParseSession(secret, renewed.Value, server.Clock.Now())
	if err != nil || renewed.Value == session.Value || newID != oldID || !expiry.Equal(start.Add(1120*time.Hour)) {
		t.Fatalf("renewed expiry = %v, err = %v, same user = %v", expiry, err, newID == oldID)
	}
	renewedCSRF := requireCookie(t, resp.Cookies(), "baton_csrf")
	oldCSRF := requireCookie(t, cookies, "baton_csrf")
	if renewedCSRF.Value != oldCSRF.Value || renewedCSRF.MaxAge != renewed.MaxAge {
		t.Fatal("renewal changed the CSRF token or issued it with a different lifetime")
	}
	server.Clock.Advance(321 * time.Hour)
	resp, body = request(t, server, http.MethodPatch, "/api/me", `{"name":"Alice"}`, renewedCSRF.Value, renewed, renewedCSRF)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("at +721h got %d %s", resp.StatusCode, body)
	}
}

func TestSessionRenewalReplacesMissingOrInvalidCSRF(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	session := requireCookie(t, login(t, server), "baton_session")
	server.Clock.Advance(400 * time.Hour)

	for _, name := range []string{"missing", "invalid"} {
		t.Run(name, func(t *testing.T) {
			cookies := []*http.Cookie{session}
			if name == "invalid" {
				cookies = append(cookies, &http.Cookie{Name: "baton_csrf", Value: strings.Repeat("z", 64)})
			}
			resp, body := request(t, server, http.MethodGet, "/api/me", "", "", cookies...)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/me = %d %s", resp.StatusCode, body)
			}
			renewed := requireCookie(t, resp.Cookies(), "baton_session")
			csrf := requireCookie(t, resp.Cookies(), "baton_csrf")
			raw, err := hex.DecodeString(csrf.Value)
			if renewed.Value == session.Value || err != nil || len(raw) != 32 || csrf.MaxAge != renewed.MaxAge {
				t.Fatal("expected a renewed session and a fresh 32-byte CSRF token with the same lifetime")
			}
			resp, body = request(t, server, http.MethodPatch, "/api/me", `{"name":"Alice"}`, csrf.Value, renewed, csrf)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("PATCH /api/me with renewed cookies = %d %s", resp.StatusCode, body)
			}
		})
	}
}

func TestSessionForDeletedUserIsUnauthorized(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	session := requireCookie(t, login(t, server), "baton_session")
	tag, err := server.Pool.Exec(t.Context(), "DELETE FROM users WHERE email = $1", "alice@x.com")
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("deleted %d users, err = %v, want one deleted user", tag.RowsAffected(), err)
	}
	resp, body := request(t, server, http.MethodGet, "/api/me", "", "", session)
	if resp.StatusCode != http.StatusUnauthorized || body != `{"error":{"code":"unauthorized","message":"unauthorized"}}` {
		t.Fatalf("GET /api/me = %d %s, want 401 unauthorized", resp.StatusCode, body)
	}
}

func TestBrokenCookieIs401(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.JWTSecret = secret
	}))
	now := server.Clock.Now()
	expired, err := auth.SignSession(secret, uuid.New(), now.Add(-2*time.Hour), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	wrongSecret, err := auth.SignSession([]byte("abcdef0123456789abcdef0123456789"), uuid.New(), now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"garbage": "garbage", "expired": expired, "wrong secret": wrongSecret} {
		t.Run(name, func(t *testing.T) {
			resp, body := request(t, server, http.MethodGet, "/api/me", "", "", &http.Cookie{Name: "baton_session", Value: value})
			if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, `"code":"unauthorized"`) {
				t.Errorf("GET /api/me = %d %s, want unauthorized", resp.StatusCode, body)
			}
		})
	}
}

func TestCSRFWithoutAuthenticationFailsClosed(t *testing.T) {
	t.Parallel()
	handler := middleware.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, token := range []string{"", strings.Repeat("a", 64)} {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		if token != "" {
			req.Header.Set("X-CSRF-Token", token)
			req.AddCookie(&http.Cookie{Name: middleware.CSRFCookieName, Value: token})
		}
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != http.StatusForbidden || !strings.Contains(resp.Body.String(), `"code":"csrf"`) {
			t.Errorf("unsafe request without identity = %d %s, want 403 csrf", resp.Code, resp.Body)
		}
	}
}

func TestCSRFRequiredForCookieWrites(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	cookies := login(t, server)
	csrf := requireCookie(t, cookies, "baton_csrf")
	for _, header := range []string{"", strings.Repeat("z", len(csrf.Value))} {
		resp, body := request(t, server, http.MethodPatch, "/api/me", `{"name":"Changed"}`, header, cookies...)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"code":"csrf"`) {
			t.Fatalf("PATCH /api/me = %d %s, want csrf error", resp.StatusCode, body)
		}
	}
	resp, body := request(t, server, http.MethodGet, "/api/me", "", "", cookies...)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"name":"alice"`) {
		t.Fatalf("GET /api/me = %d %s, want original name", resp.StatusCode, body)
	}
	resp, body = request(t, server, http.MethodPatch, "/api/me", `{"name":"  Changed  "}`, csrf.Value, cookies...)
	var data struct {
		User struct {
			Name string
		}
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil || resp.StatusCode != http.StatusOK || data.User.Name != "Changed" {
		t.Fatalf("PATCH /api/me = %d %s, want updated name", resp.StatusCode, body)
	}
}

func TestCSRFNotRequiredForReads(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	session := requireCookie(t, login(t, server), "baton_session")
	resp, body := request(t, server, http.MethodGet, "/api/me", "", "", session)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me = %d %s, want 200", resp.StatusCode, body)
	}
}

func TestAuthCookieSecureUsesConfiguredAppURL(t *testing.T) {
	for appURL, secure := range map[string]bool{
		"https://baton.example.com": true,
		"http://127.0.0.1:3000":     false,
	} {
		t.Run(appURL, func(t *testing.T) {
			t.Setenv("BATON_APP_URL", appURL)
			t.Setenv("BATON_ENV", "development")
			t.Setenv("BATON_DEV_VERIFICATION_CODE", "")
			t.Setenv("BATON_DATABASE_URL", "postgres://127.0.0.1/baton")
			t.Setenv("BATON_JWT_SECRET", strings.Repeat("x", 32))
			t.Setenv("BATON_PORT", "")
			t.Setenv("BATON_ALLOW_SIGNUP", "")
			t.Setenv("BATON_AUTH_TOKEN_TTL", "")
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			recorder := httptest.NewRecorder()
			for _, name := range []string{middleware.SessionCookieName, middleware.CSRFCookieName} {
				middleware.SetAuthCookie(recorder, cfg, name, "value", time.Now())
			}
			response := recorder.Result()
			defer response.Body.Close()
			cookies := response.Cookies()
			if len(cookies) != 2 {
				t.Fatalf("got %d auth cookies, want 2", len(cookies))
			}
			for _, cookie := range cookies {
				if cookie.Secure != secure {
					t.Errorf("%s Secure = %t, want %t", cookie.Name, cookie.Secure, secure)
				}
			}
		})
	}
}

func TestCanceledContextSilencesErrorLogsWhileDBErrorsStillLog(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	cfg := config.Config{JWTSecret: secret, AuthTokenTTL: time.Hour}
	sessionToken, err := auth.SignSession(secret, uuid.New(), now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	pat := "bat_" + strings.Repeat("a", 40)
	runToken := "bat_run_" + strings.Repeat("b", 40)
	wsID := uuid.New()

	livePool := testutil.NewDB(t)
	brokenPool := testutil.NewEmptyDB(t)

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	cases := []struct {
		name    string
		wantMsg string
	}{
		{name: "session user", wantMsg: "load session user"},
		{name: "pat lookup", wantMsg: "authenticate access token"},
		{name: "run token lookup", wantMsg: "authenticate run token"},
		{name: "member workspace scope", wantMsg: "load workspace scope"},
		{name: "run workspace scope", wantMsg: "load run workspace scope"},
	}

	runCase := func(t *testing.T, useBrokenDB bool, reqCtx context.Context, name string) (int, string) {
		t.Helper()
		pool := livePool
		if useBrokenDB {
			pool = brokenPool
		}
		q := db.New(pool)
		var logs testutil.LogBuffer
		logger := slog.New(slog.NewTextHandler(&logs, nil))
		authDeps := middleware.Deps{
			Account: service.NewAccountService(pool, q, cfg, nowFn, logger),
			Tokens:  service.NewTokenService(q, nowFn),
			Runs:    service.NewRunService(pool, q, nowFn),
			Config:  cfg,
			Now:     nowFn,
			Logger:  logger,
		}
		wsDeps := middleware.WorkspaceDeps{
			Workspaces: service.NewWorkspaceService(pool, q, nowFn),
			Logger:     logger,
		}

		req := httptest.NewRequestWithContext(reqCtx, http.MethodGet, "/api/test", nil)
		var h http.Handler
		switch name {
		case "session user":
			req.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: sessionToken})
			h = middleware.RequireActor(authDeps)(okHandler)
		case "pat lookup":
			req.Header.Set("Authorization", "Bearer "+pat)
			h = middleware.RequireActor(authDeps)(okHandler)
		case "run token lookup":
			req.Header.Set("Authorization", "Bearer "+runToken)
			h = middleware.RequireActor(authDeps)(okHandler)
		case "member workspace scope":
			req.Header.Set("X-Workspace-ID", wsID.String())
			h = middleware.RequireWorkspace(wsDeps)(okHandler)
		case "run workspace scope":
			req = req.WithContext(service.WithRunPrincipal(req.Context(), service.RunPrincipal{
				WorkspaceID: wsID, RunID: uuid.New(), AgentID: uuid.New(), Scope: "issue",
			}, runToken))
			req.Header.Set("X-Workspace-ID", wsID.String())
			h = middleware.RequireWorkspace(wsDeps)(okHandler)
		default:
			t.Fatalf("unknown case %q", name)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, logs.String()
	}

	for _, tc := range cases {
		t.Run(tc.name+"/canceled", func(t *testing.T) {
			canceledCtx, cancel := context.WithCancel(t.Context())
			cancel()
			code, logOut := runCase(t, false, canceledCtx, tc.name)
			if code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", code)
			}
			if strings.Contains(logOut, "level=ERROR") {
				t.Fatalf("canceled context emitted ERROR log: %s", logOut)
			}
		})
		t.Run(tc.name+"/db_error", func(t *testing.T) {
			code, logOut := runCase(t, true, t.Context(), tc.name)
			if code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", code)
			}
			if !strings.Contains(logOut, "level=ERROR") || !strings.Contains(logOut, tc.wantMsg) {
				t.Fatalf("genuine DB error missing ERROR log %q: %s", tc.wantMsg, logOut)
			}
		})
	}
}
