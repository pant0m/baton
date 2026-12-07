package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChiefWorkflowCLI(t *testing.T) {
	const path = "/api/issues/ALP-12"
	comment := `{"comment":{"id":"c1","author":` + testAgent + `,"body":"Also include 开业"},"delivery":"steered"}`
	for _, tc := range []struct {
		args     []string
		input    string
		want     string
		requests []expectedRequest
	}{
		{
			args:     []string{"issue", "update", "ALP-12", "--title", "New title", "--revision", "2", "-", "--output", "json"},
			input:    "Also include 开业",
			want:     testIssue,
			requests: []expectedRequest{{method: "PATCH", path: path, body: `{"description":"Also include 开业","revision":2,"title":"New title"}`, response: testIssue}},
		},
		{
			args: []string{"comment", "add", "ALP-12", "--body", "Also include 开业", "--steer", "文案助手"},
			want: "Delivery: steered",
			requests: []expectedRequest{
				{method: "POST", path: path + "/comments", body: `{"body":"Also include 开业","steer_agent_id":"文案助手"}`, response: comment, status: 201},
				{method: "GET", path: "/api/agents?include_archived=true", response: `{"agents":[{"id":"` + testAgentID + `","name":"Writer"}]}`},
			},
		},
		{
			args:     []string{"runtime", "models", mcpTestRuntimeOnline, "--output", "json"},
			want:     `"default_model":"default"`,
			requests: []expectedRequest{{method: "GET", path: "/api/runtimes/" + mcpTestRuntimeOnline + "/models", response: `{"default_model":"default","models":[]}`}},
		},
		{
			args:     []string{"skill", "list", "--output", "json"},
			want:     `"name":"copy"`,
			requests: []expectedRequest{{method: "GET", path: "/api/skills", response: `{"skills":[{"id":"skill-1","name":"copy"}]}`}},
		},
	} {
		t.Run(strings.Join(tc.args[:2], " "), func(t *testing.T) {
			issueTestServer(t, tc.requests...)
			out, stderr, err := runIssueCLI(t, tc.input, tc.args...)
			if err != nil || stderr != "" || !strings.Contains(out, tc.want) {
				t.Fatalf("stdout = %q, stderr = %q, error = %v, want %q", out, stderr, err, tc.want)
			}
		})
	}
}

func TestChiefWorkflowMCP(t *testing.T) {
	const path = "/api/issues/ALP-12"
	for _, tc := range []struct {
		name    string
		args    map[string]any
		request expectedRequest
		want    string
	}{
		{
			name: "baton_create_agent",
			args: map[string]any{"name": "文案助手", "description": "Short copy", "instructions": "Write in Chinese.", "model": "default", "runtime_id": mcpTestRuntimeOnline, "thinking_level": "low", "max_concurrency": 1, "visibility": "private"},
			request: expectedRequest{method: "POST", path: "/api/agents", status: 201,
				body:     `{"description":"Short copy","instructions":"Write in Chinese.","max_concurrency":1,"model":"default","name":"文案助手","runtime_id":"` + mcpTestRuntimeOnline + `","thinking_level":"low","visibility":"private"}`,
				response: `{"name":"文案助手"}`},
			want: `"name":"文案助手"`,
		},
		{
			name: "baton_update_issue",
			args: map[string]any{"issue": "ALP-12", "description": "", "revision": 2},
			request: expectedRequest{method: "PATCH", path: path,
				body: `{"description":"","revision":2}`, response: `{"description":""}`},
			want: `"description":""`,
		},
		{
			name: "baton_update_issue",
			args: map[string]any{"issue": "ALP-12", "done_checks": []map[string]any{}},
			request: expectedRequest{method: "PATCH", path: path,
				body: `{"done_checks":[]}`, response: `{"done_checks":[]}`},
			want: `"done_checks":[]`,
		},
		{
			name: "baton_add_comment",
			args: map[string]any{"issue": "ALP-12", "body": "Also include 开业", "steer_agent_id": "文案助手"},
			request: expectedRequest{method: "POST", path: path + "/comments", status: 201,
				body: `{"body":"Also include 开业","steer_agent_id":"文案助手"}`, response: `{"delivery":"queued"}`},
			want: `"delivery":"queued"`,
		},
		{
			name: "baton_list_runtimes",
			request: expectedRequest{method: "GET", path: "/api/runtimes",
				response: `{"runtimes":[{"id":"` + mcpTestRuntimeOnline + `","online":true}]}`},
			want: `"online":true`,
		},
		{
			name: "baton_list_runtime_models",
			args: map[string]any{"runtime_id": mcpTestRuntimeOnline},
			request: expectedRequest{method: "GET", path: "/api/runtimes/" + mcpTestRuntimeOnline + "/models",
				response: `{"default_model":"default","models":[]}`},
			want: `"default_model":"default"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issueTestServer(t, tc.request)
			h := startMCPServeHarness(t, Deps{})
			h.sendLineJSON(t, map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": tc.name, "arguments": tc.args},
			})
			out, _ := decodeToolTextJSON(t, h.readLineJSON(t), false)
			var compact bytes.Buffer
			if err := json.Compact(&compact, []byte(out)); err != nil || !strings.Contains(compact.String(), tc.want) {
				t.Fatalf("result = %s, want %s", out, tc.want)
			}
		})
	}
}

func TestChiefRunSteeringCLIAndMCP(t *testing.T) {
	testHome(t)
	token := "bat_run_" + strings.Repeat("c", 40)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-Workspace-ID") != workspaceID ||
			r.Method != http.MethodPost || r.URL.Path != "/api/issues/ALP-12/comments" {
			t.Errorf("unexpected steering request %s %s", r.Method, r.URL.Path)
		}
		var input map[string]string
		err := json.NewDecoder(r.Body).Decode(&input)
		ref := input["steer_agent_id"]
		if err != nil || input["body"] != "Include 开业" || ref != "文案助手" && ref != testAgentID {
			t.Errorf("unexpected steering input %+v, %v", input, err)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"delivery":"queued"}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv("BATON_API_URL", server.URL)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)
	t.Setenv("BATON_RUN_TOKEN", token)
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "1")
	out, stderr, err := runIssueCLI(t, "", "comment", "add", "ALP-12", "--body", "Include 开业", "--steer", "文案助手", "--output", "json")
	if err != nil || stderr != "" || !strings.Contains(out, `"queued"`) {
		t.Fatalf("steer CLI stdout=%q stderr=%q err=%v", out, stderr, err)
	}
	h := startMCPServeHarness(t, Deps{})
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
			"name": "baton_add_comment", "arguments": map[string]any{
				"issue": "ALP-12", "body": "Include 开业", "steer_agent_id": testAgentID,
			},
		},
	})
	_, result := decodeToolTextJSON(t, h.readLineJSON(t), false)
	if result["delivery"] != "queued" {
		t.Fatalf("steer MCP result=%v", result)
	}
}

func TestDelegatedChatExposesIssueCreationWithoutChiefTools(t *testing.T) {
	t.Setenv("BATON_RUN_SCOPE", "chat_issue_creation")
	t.Setenv("BATON_RUN_TOKEN", "test-token")
	available := make(map[string]bool)
	for _, tool := range availableMCPTools() {
		available[tool.Name] = true
	}
	if !available["baton_create_issue"] || !available["baton_list_issues"] ||
		available["baton_move_issue"] || available["baton_create_agent"] {
		t.Fatalf("unexpected MCP tools for delegated chat: %v", available)
	}
}

// Models the CLI names but cannot run are listed apart with the CLI's reason, never as usable rows.
func TestRuntimeModelsTableListsUnavailableModelsApart(t *testing.T) {
	issueTestServer(t, expectedRequest{method: "GET", path: "/api/runtimes/" + mcpTestRuntimeOnline + "/models",
		response: `{"models":[{"id":"opus","name":"Opus 5.5"}],"unavailable":[{"id":"claude-fable-5-2","name":"Fable 5.2","reason":"Requires a newer version of Claude Code"}]}`})
	out, stderr, err := runIssueCLI(t, "", "runtime", "models", mcpTestRuntimeOnline)
	if err != nil || stderr != "" {
		t.Fatalf("stdout = %q, stderr = %q, error = %v", out, stderr, err)
	}
	usable, unavailable, found := strings.Cut(out, "Not available on this machine:")
	if !found || !strings.Contains(usable, "opus") || strings.Contains(usable, "claude-fable-5-2") ||
		!strings.Contains(unavailable, "claude-fable-5-2") || !strings.Contains(unavailable, "Requires a newer version of Claude Code") {
		t.Fatalf("stdout = %q", out)
	}
}
