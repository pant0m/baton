package handler_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"baton/server/internal/handler"
	"baton/server/internal/testutil"
)

func TestHealthOK(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	checkHealth(t, server.URL, http.StatusOK, `{"status":"ok"}`)
}

func TestHealthUnavailableWhenDatabaseIsDown(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	server.Pool.Close()
	checkHealth(t, server.URL, http.StatusServiceUnavailable, `{"status":"unavailable"}`)
}

func TestPanicBecomesInternalError(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	h := handler.New(handler.Deps{
		Pool:   testutil.NewDB(t),
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	routes := h.RoutesWithPanicForTest()

	response := httptest.NewRecorder()
	routes.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/panic", nil))
	checkJSON(t, response.Code, response.Header(), response.Body.String(), http.StatusInternalServerError,
		`{"error":{"code":"internal","message":"internal error"}}`)
	if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), "test panic") {
		t.Errorf("panic value was not logged at error level: %s", logs.String())
	}

	response = httptest.NewRecorder()
	routes.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health", nil))
	checkJSON(t, response.Code, response.Header(), response.Body.String(), http.StatusOK, `{"status":"ok"}`)
}

func TestNotFoundUsesUnifiedError(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	checkRequest(t, server.URL+"/nope", http.MethodGet, http.StatusNotFound,
		`{"error":{"code":"not_found","message":"not found"}}`)
}

func TestMethodNotAllowedUsesUnifiedError(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t)
	checkRequest(t, server.URL+"/health", http.MethodPost, http.StatusMethodNotAllowed,
		`{"error":{"code":"method_not_allowed","message":"method not allowed"}}`)
}

func checkHealth(t *testing.T, url string, wantStatus int, wantBody string) {
	t.Helper()
	checkRequest(t, url+"/health", http.MethodGet, wantStatus, wantBody)
}

func checkRequest(t *testing.T, url string, method string, wantStatus int, wantBody string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	checkJSON(t, resp.StatusCode, resp.Header, string(body), wantStatus, wantBody)
}

func checkJSON(t *testing.T, status int, headers http.Header, body string, wantStatus int, wantBody string) {
	t.Helper()
	if status != wantStatus || strings.TrimSpace(body) != wantBody {
		t.Errorf("response = %d %s, want %d %s", status, body, wantStatus, wantBody)
	}
	if contentType := headers.Get("Content-Type"); contentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", contentType)
	}
}
