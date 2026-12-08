package handler_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"baton/server/internal/handler"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
)

func TestAppOAuthCallbackReturnsToTheStartPage(t *testing.T) {
	t.Parallel()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "app-access", "refresh_token": "app-refresh"})
	}))
	defer provider.Close()
	s := testutil.NewServerWithDeps(t, handler.Deps{OAuthHTTPClient: provider.Client()})
	client, csrf := loginClient(t, s)
	ws := createStatusWorkspace(t, s, client, csrf)
	resp, body := workspaceResourceRequest(t, client, s, ws, csrf, http.MethodPost, "/api/mcp-servers", fmt.Sprintf(
		`{"name":"calendar","transport":"http","url":"https://calendar.example.test/mcp","allowed_accounts":"both",
		"oauth":{"enabled":true,"client_id":"calendar","auth_url":%q,"token_url":%q}}`, provider.URL+"/authorize", provider.URL+"/token"))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create app = %d %s", resp.StatusCode, body)
	}
	var app service.WorkspaceMCPServer
	if err := json.Unmarshal([]byte(body), &app); err != nil {
		t.Fatal(err)
	}
	start := func(path, payload string) string {
		t.Helper()
		resp, body := workspaceResourceRequest(t, client, s, ws, csrf, http.MethodPost, path, payload)
		var out service.MCPOAuthStartResult
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("start %s = %d %s", path, resp.StatusCode, body)
		}
		return out.State
	}
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	callback := func(query string) string {
		t.Helper()
		resp, err := noRedirect.Get(s.URL + "/api/mcp/oauth/callback?" + query)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("callback %s = %d", query, resp.StatusCode)
		}
		return resp.Header.Get("Location")
	}
	teamStart := "/api/mcp-servers/" + app.ID.String() + "/oauth/start"
	appsPage := "/apps?app=" + app.ID.String()
	for _, tc := range []struct{ path, payload, query, want string }{
		{teamStart, `{"return_to":"apps"}`, "error=access_denied", appsPage + "&oauth=denied"},
		{teamStart, `{"return_to":"apps"}`, "code=team", appsPage + "&oauth=connected"},
		{teamStart, "", "error=access_denied", "/settings/mcp?oauth=denied"},
		{"/api/apps/" + app.ID.String() + "/personal/start", `{"allow_shared_machines":false}`, "error=access_denied", appsPage + "&oauth=denied"},
	} {
		state := start(tc.path, tc.payload)
		if got := callback(tc.query + "&state=" + url.QueryEscape(state)); !strings.HasSuffix(got, tc.want) {
			t.Fatalf("%s %s returned to %q, want suffix %q", tc.payload, tc.query, got, tc.want)
		}
	}
	// Runs keep using the stored team token while a reconnect flow is open, so the status must not hide it.
	start(teamStart, `{"return_to":"apps"}`)
	resp, body = workspaceResourceRequest(t, client, s, ws, csrf, http.MethodGet, "/api/mcp-servers", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"oauth_status":"connected"`) {
		t.Fatalf("status during a reconnect flow = %d %s", resp.StatusCode, body)
	}
	resp, body = workspaceResourceRequest(t, client, s, ws, csrf, http.MethodPost, teamStart, `{"return_to":"elsewhere"}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"field":"return_to"`) {
		t.Fatalf("unknown return page = %d %s", resp.StatusCode, body)
	}
	resp, body = workspaceResourceRequest(t, client, s, ws, csrf, http.MethodPatch, "/api/apps/"+app.ID.String()+"/personal", `{"allow_shared_machines":true}`)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, `"code":"app_connection_not_found"`) {
		t.Fatalf("machine option without a connection = %d %s", resp.StatusCode, body)
	}
}

func TestAppOAuthCallbackThatCannotCompleteEndsOnAPage(t *testing.T) {
	t.Parallel()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "app-access"})
	}))
	defer provider.Close()
	s := testutil.NewServerWithDeps(t, handler.Deps{OAuthHTTPClient: provider.Client()})
	client, csrf := loginClient(t, s)
	ws := createStatusWorkspace(t, s, client, csrf)
	resp, body := workspaceResourceRequest(t, client, s, ws, csrf, http.MethodPost, "/api/mcp-servers", fmt.Sprintf(
		`{"name":"calendar","transport":"http","url":"https://calendar.example.test/mcp","allowed_accounts":"both",
		"oauth":{"enabled":true,"client_id":"calendar","auth_url":%q,"token_url":%q}}`, provider.URL+"/authorize", provider.URL+"/token"))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create app = %d %s", resp.StatusCode, body)
	}
	var app service.WorkspaceMCPServer
	if err := json.Unmarshal([]byte(body), &app); err != nil {
		t.Fatal(err)
	}
	start := func() string {
		t.Helper()
		resp, body := workspaceResourceRequest(t, client, s, ws, csrf, http.MethodPost, "/api/apps/"+app.ID.String()+"/personal/start", `{"allow_shared_machines":false}`)
		var out service.MCPOAuthStartResult
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("start = %d %s", resp.StatusCode, body)
		}
		return out.State
	}
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	navigate := func(query string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, s.URL+"/api/mcp/oauth/callback?"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, string(raw)
	}
	appsPage := "/apps?app=" + app.ID.String()
	expired := start()
	if _, err := s.Pool.Exec(t.Context(), `UPDATE mcp_oauth_states SET expires_at=now()-interval '1 minute' WHERE state=$1`, expired); err != nil {
		t.Fatal(err)
	}
	if resp, _ := navigate("code=late&state=" + url.QueryEscape(expired)); resp.StatusCode != http.StatusFound || !strings.HasSuffix(resp.Header.Get("Location"), appsPage+"&oauth=failed") {
		t.Fatalf("expired flow = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, query := range []string{"error=access_denied&state=unknown", "code=x&state=unknown", "error=access_denied"} {
		resp, page := navigate(query)
		if resp.StatusCode != http.StatusBadRequest || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") ||
			!strings.Contains(page, `<a href="http`) || strings.Contains(page, "oauth_denied") {
			t.Fatalf("%s = %d %s %s", query, resp.StatusCode, resp.Header.Get("Content-Type"), page)
		}
	}
	other, _ := loginClientForEmail(t, s, "bob@x.com")
	foreign := start()
	req, _ := http.NewRequest(http.MethodGet, s.URL+"/api/mcp/oauth/callback?code=x&state="+url.QueryEscape(foreign), nil)
	stranger := *other
	stranger.CheckRedirect = noRedirect.CheckRedirect
	resp, err := stranger.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("another member's flow = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp, body := navigate("format=json&code=x&state=unknown"); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"invalid_oauth_state"`) {
		t.Fatalf("JSON callers keep the error response: %d %s", resp.StatusCode, body)
	}
}
