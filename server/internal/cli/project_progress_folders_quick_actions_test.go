package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestProjectProgressFoldersAndQuickActionsCLIAndMCP(t *testing.T) {
	wsID := uuid.NewString()
	projectID := uuid.NewString()
	folderID := uuid.NewString()
	qaID := uuid.NewString()
	issueID := uuid.NewString()
	agentID := uuid.NewString()

	progressJSON := `{"points":[{"week_start":"2026-06-01","scope":4,"completed":1},{"week_start":"2026-06-08","scope":5,"completed":3}],"forecast_completion_date":"2026-06-22","weekly_completion_rate":2}`
	folderJSON := `{"id":"` + folderID + `","workspace_id":"` + wsID + `","name":"Platform","position":0,"created_by":"` + uuid.NewString() + `","created_at":"2026-06-01T00:00:00Z","updated_at":"2026-06-01T00:00:00Z"}`
	foldersListJSON := `{"folders":[` + folderJSON + `]}`
	projectJSON := `{"id":"` + projectID + `","name":"Core","status":"in_progress","priority":"medium","folder_id":"` + folderID + `"}`
	qaJSON := `{"id":"` + qaID + `","workspace_id":"` + wsID + `","name":"My Check","description":"","prompt":"Check tests","target_agent_id":"` + agentID + `","target_squad_id":null,"target_status_key":"","visibility":"private","use_count":2,"created_by":"` + uuid.NewString() + `","created_at":"2026-06-01T00:00:00Z","updated_at":"2026-06-01T00:00:00Z"}`
	qaListJSON := `{"quick_actions":[` + qaJSON + `]}`
	qaRunJSON := `{"comment_id":"` + uuid.NewString() + `","moved_status_key":"in_review"}`

	type recorded struct {
		method string
		path   string
		body   map[string]any
	}
	var calls []recorded

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		if len(rawBody) > 0 {
			_ = json.Unmarshal(rawBody, &parsed)
		}
		calls = append(calls, recorded{method: r.Method, path: r.URL.Path, body: parsed})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/"+projectID+"/progress":
			_, _ = w.Write([]byte(progressJSON))
		case r.Method == http.MethodGet && r.URL.Path == "/api/project-folders":
			_, _ = w.Write([]byte(foldersListJSON))
		case r.Method == http.MethodPost && r.URL.Path == "/api/project-folders":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(folderJSON))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/project-folders/"+folderID:
			_, _ = w.Write([]byte(folderJSON))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/project-folders/"+folderID:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(projectJSON))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/projects/"+projectID:
			_, _ = w.Write([]byte(projectJSON))
		case r.Method == http.MethodGet && r.URL.Path == "/api/quick-actions":
			_, _ = w.Write([]byte(qaListJSON))
		case r.Method == http.MethodPost && r.URL.Path == "/api/quick-actions":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(qaJSON))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/quick-actions/"+qaID:
			_, _ = w.Write([]byte(qaJSON))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/quick-actions/"+qaID:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/"+issueID+"/quick-actions/"+qaID+"/run":
			_, _ = w.Write([]byte(qaRunJSON))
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

	// 1. Project progress CLI
	out := runCLI("project", "progress", projectID)
	if !strings.Contains(out, "2026-06-08") || !strings.Contains(out, "2026-06-22") {
		t.Fatalf("project progress table = %q", out)
	}
	if out := runCLI("project", "progress", projectID, "--output", "json"); out != progressJSON+"\n" {
		t.Fatalf("project progress json = %q", out)
	}

	// 2. Project folder CLI + project --folder flag
	out = runCLI("project", "folder", "list")
	if !strings.Contains(out, "Platform") {
		t.Fatalf("folder list = %q", out)
	}
	out = runCLI("project", "folder", "create", "--name", "Platform", "--position", "0")
	if !strings.Contains(out, folderID) {
		t.Fatalf("folder create = %q", out)
	}
	_ = runCLI("project", "folder", "rename", folderID, "--name", "Core Platform")
	_ = runCLI("project", "folder", "move", projectID, "--folder", folderID)
	_ = runCLI("project", "folder", "move", projectID, "--none")
	_ = runCLI("project", "update", projectID, "--folder", folderID)
	_ = runCLI("project", "folder", "delete", folderID)

	// Verify move --none sent folder_id: null
	foundNullMove := false
	for _, c := range calls {
		if c.method == http.MethodPatch && c.path == "/api/projects/"+projectID {
			if v, ok := c.body["folder_id"]; ok && v == nil {
				foundNullMove = true
			}
		}
	}
	if !foundNullMove {
		t.Fatalf("expected PATCH /api/projects/%s with folder_id: null", projectID)
	}

	// 3. Quick actions CLI with --visibility
	out = runCLI("quick-action", "list")
	if !strings.Contains(out, "My Check") || !strings.Contains(out, "private") {
		t.Fatalf("quick-action list = %q", out)
	}
	_ = runCLI("quick-action", "create", "--name", "My Check", "--prompt", "Check tests", "--agent", agentID, "--visibility", "private")
	_ = runCLI("quick-action", "update", qaID, "--visibility", "workspace")
	out = runCLI("quick-action", "run", qaID, issueID)
	if !strings.Contains(out, "in_review") {
		t.Fatalf("quick-action run = %q", out)
	}
	_ = runCLI("quick-action", "delete", qaID)

	// Verify create sent visibility=private and update sent visibility=workspace.
	var sawCreatePriv, sawUpdateWS bool
	for _, c := range calls {
		if c.method == http.MethodPost && c.path == "/api/quick-actions" && c.body["visibility"] == "private" {
			sawCreatePriv = true
		}
		if c.method == http.MethodPatch && c.path == "/api/quick-actions/"+qaID && c.body["visibility"] == "workspace" {
			sawUpdateWS = true
		}
	}
	if !sawCreatePriv || !sawUpdateWS {
		t.Fatalf("expected quick action create/update visibility payloads: createPriv=%v updateWS=%v", sawCreatePriv, sawUpdateWS)
	}

	// 4. MCP tools for Chief of Staff
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", wsID)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_0123456789abcdef0123456789abcdef01234567")
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "1")
	s := &mcpStdioServer{deps: Deps{}}
	mcpCases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"baton_project_progress", map[string]any{"project_id": projectID}, "2026-06-22"},
		{"baton_project_folder_list", map[string]any{}, "Platform"},
		{"baton_project_folder_create", map[string]any{"name": "Platform"}, folderID},
		{"baton_project_folder_update", map[string]any{"folder_id": folderID, "name": "Renamed"}, folderID},
		{"baton_project_update", map[string]any{"project_id": projectID, "folder_id": folderID}, folderID},
		{"baton_project_folder_delete", map[string]any{"folder_id": folderID}, `"deleted": true`},
		{"baton_quick_action_list", map[string]any{}, "My Check"},
		{"baton_quick_action_create", map[string]any{"name": "My Check", "prompt": "Check tests", "visibility": "private"}, "private"},
		{"baton_quick_action_update", map[string]any{"quick_action_id": qaID, "visibility": "workspace"}, qaID},
		{"baton_quick_action_run", map[string]any{"quick_action_id": qaID, "issue": issueID}, "in_review"},
		{"baton_quick_action_delete", map[string]any{"quick_action_id": qaID}, `"deleted": true`},
	}
	for _, tc := range mcpCases {
		params, _ := json.Marshal(map[string]any{"name": tc.name, "arguments": tc.args})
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

	if !isChiefOpsReadOnlyMCPTool("baton_project_progress") || !isChiefOpsReadOnlyMCPTool("baton_project_folder_list") {
		t.Fatal("project progress and folder list should be available in read-only scope")
	}
	if isChiefOpsReadOnlyMCPTool("baton_project_folder_delete") || isChiefOpsReadOnlyMCPTool("baton_quick_action_create") {
		t.Fatal("mutating folder/quick-action tools must not be read-only")
	}
}
