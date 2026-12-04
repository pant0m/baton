package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestProjectArchiveRestoreAndSubscribeCLIAndMCP(t *testing.T) {
	wsID := uuid.NewString()
	projectID := uuid.NewString()
	ap1 := uuid.NewString()
	ap2 := uuid.NewString()

	archivedJSON := `{"id":"` + projectID + `","name":"Core Platform","status":"in_progress","priority":"high","archived_at":"2026-06-01T10:00:00Z","paused_autopilot_ids":["` + ap1 + `","` + ap2 + `"]}`
	restoredJSON := `{"id":"` + projectID + `","name":"Core Platform","status":"in_progress","priority":"high","archived_at":null}`
	subTrueJSON := `{"subscribed":true,"subscriber_count":2}`
	subFalseJSON := `{"subscribed":false,"subscriber_count":1}`

	var routes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routes = append(routes, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/"+projectID+"/archive":
			_, _ = w.Write([]byte(archivedJSON))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/"+projectID+"/restore":
			_, _ = w.Write([]byte(restoredJSON))
		case r.Method == http.MethodPut && r.URL.Path == "/api/projects/"+projectID+"/subscription":
			_, _ = w.Write([]byte(subTrueJSON))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/projects/"+projectID+"/subscription":
			_, _ = w.Write([]byte(subFalseJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"unexpected route"}}`))
		}
	}))
	defer srv.Close()

	home := testHome(t)
	writeTestConfig(t, home, Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: wsID})

	runCLI := func(args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		cmd := NewRootCmd(Deps{Out: &out, Err: &errBuf})
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("baton %s failed: %v (stderr=%s)", strings.Join(args, " "), err, errBuf.String())
		}
		return out.String()
	}

	out := runCLI("project", "archive", projectID)
	if !strings.Contains(out, "Core Platform") || !strings.Contains(out, "Paused 2 autopilots") {
		t.Fatalf("project archive table = %q", out)
	}
	if out := runCLI("project", "archive", projectID, "--output", "json"); out != archivedJSON+"\n" {
		t.Fatalf("project archive json = %q", out)
	}
	out = runCLI("project", "restore", projectID)
	if !strings.Contains(out, "Core Platform") {
		t.Fatalf("project restore table = %q", out)
	}
	out = runCLI("project", "subscribe", projectID)
	if !strings.Contains(out, "Subscribed to project "+projectID) || !strings.Contains(out, "2 subscribers") {
		t.Fatalf("project subscribe text = %q", out)
	}
	if out := runCLI("project", "subscribe", projectID, "--output", "json"); out != subTrueJSON+"\n" {
		t.Fatalf("project subscribe json = %q", out)
	}
	out = runCLI("project", "unsubscribe", projectID)
	if !strings.Contains(out, "Unsubscribed from project "+projectID) || !strings.Contains(out, "1 subscriber)") {
		t.Fatalf("project unsubscribe text = %q", out)
	}

	// MCP tools: available to Chief of Staff, not in read-only chat scope.
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", wsID)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_0123456789abcdef0123456789abcdef01234567")
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "1")
	s := &mcpStdioServer{deps: Deps{}}
	for _, tc := range []struct {
		name string
		want string
	}{
		{"baton_project_archive", ap1},
		{"baton_project_restore", `"archived_at": null`},
	} {
		params, _ := json.Marshal(map[string]any{
			"name":      tc.name,
			"arguments": map[string]any{"project_id": projectID},
		})
		resp := s.handleToolsCall(t.Context(), jsonRPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage("1"),
			Method:  "tools/call",
			Params:  params,
		})
		if resp.Error != nil {
			t.Fatalf("MCP %s RPC error = %+v", tc.name, resp.Error)
		}
		res, ok := resp.Result.(mcpCallToolResult)
		if !ok || res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, tc.want) {
			t.Fatalf("MCP %s result = %+v", tc.name, resp.Result)
		}
	}

	// Read-only chat scope must NOT expose archive/restore tools.
	if isChiefOpsReadOnlyMCPTool("baton_project_archive") || isChiefOpsReadOnlyMCPTool("baton_project_restore") {
		t.Fatal("archive/restore MCP tools must not be read-only")
	}
}
