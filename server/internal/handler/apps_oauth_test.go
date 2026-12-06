package handler_test

import (
	"encoding/json"
	"fmt"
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
	resp, body = workspaceResourceRequest(t, client, s, ws, csrf, http.MethodPost, teamStart, `{"return_to":"elsewhere"}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"field":"return_to"`) {
		t.Fatalf("unknown return page = %d %s", resp.StatusCode, body)
	}
	resp, body = workspaceResourceRequest(t, client, s, ws, csrf, http.MethodPatch, "/api/apps/"+app.ID.String()+"/personal", `{"allow_shared_machines":true}`)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, `"code":"app_connection_not_found"`) {
		t.Fatalf("machine option without a connection = %d %s", resp.StatusCode, body)
	}
}
