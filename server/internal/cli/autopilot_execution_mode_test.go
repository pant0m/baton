package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAutopilotExecutionModeCLIAndMCP(t *testing.T) {
	const (
		wsID    = "11111111-1111-4111-8111-111111111111"
		agentID = "22222222-2222-4222-8222-222222222222"
		apID    = "33333333-3333-4333-8333-333333333333"
	)

	type recordedCall struct {
		method, path, body string
	}
	var calls []recordedCall

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		calls = append(calls, recordedCall{r.Method, r.URL.Path, string(raw)})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/autopilots":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":              apID,
				"name":            "Daily Digest",
				"execution_mode":  "run_only",
				"trigger_kind":    "schedule",
				"enabled":         true,
				"cron_expression": "0 9 * * *",
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/autopilots/"+apID:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":              apID,
				"name":            "Daily Digest",
				"execution_mode":  "create_issue",
				"trigger_kind":    "schedule",
				"enabled":         true,
				"cron_expression": "0 9 * * *",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/autopilots":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"autopilots": []map[string]any{{
					"id":              apID,
					"name":            "Daily Digest",
					"execution_mode":  "run_only",
					"trigger_kind":    "schedule",
					"enabled":         true,
					"cron_expression": "0 9 * * *",
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "not_found", "message": "not found"}})
		}
	}))
	defer srv.Close()

	t.Setenv("BATON_HOME", t.TempDir())
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_"+strings.Repeat("a", 40))
	t.Setenv("BATON_WORKSPACE_ID", wsID)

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

	// 1. CLI create with --execution-mode run_only sends execution_mode and displays mode in table.
	createOut := runCLI("autopilot", "create",
		"--name", "Daily Digest",
		"--trigger", "schedule",
		"--cron", "0 9 * * *",
		"--execution-mode", "run_only",
		"--assignee-type", "agent",
		"--assignee-id", agentID,
		"--description-template", "Summarize yesterday.",
	)
	if !strings.Contains(createOut, "MODE") || !strings.Contains(createOut, "run_only") {
		t.Fatalf("create table output missing MODE/run_only:\n%s", createOut)
	}

	// 2. CLI update with --execution-mode create_issue sends execution_mode.
	updateOut := runCLI("autopilot", "update", apID, "--execution-mode", "create_issue")
	if !strings.Contains(updateOut, "create_issue") {
		t.Fatalf("update table output missing create_issue:\n%s", updateOut)
	}

	// 3. CLI list displays MODE column.
	listOut := runCLI("autopilot", "list")
	if !strings.Contains(listOut, "MODE") || !strings.Contains(listOut, "run_only") {
		t.Fatalf("list table output missing MODE/run_only:\n%s", listOut)
	}

	// 4. Verify CLI HTTP payloads.
	var sawCLICreate, sawCLIUpdate bool
	for _, c := range calls {
		if c.method == http.MethodPost && c.path == "/api/autopilots" && strings.Contains(c.body, `"execution_mode":"run_only"`) {
			sawCLICreate = true
		}
		if c.method == http.MethodPatch && c.path == "/api/autopilots/"+apID && strings.Contains(c.body, `"execution_mode":"create_issue"`) {
			sawCLIUpdate = true
		}
	}
	if !sawCLICreate || !sawCLIUpdate {
		t.Fatalf("expected CLI create+update payloads with execution_mode, got calls=%+v", calls)
	}

	// 5. MCP tool schemas include execution_mode on baton_autopilot_create and baton_autopilot_update.
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "1")
	s := &mcpStdioServer{}
	tools := batonMCPTools()
	for _, name := range []string{"baton_autopilot_create", "baton_autopilot_update"} {
		var found bool
		for _, tool := range tools {
			if tool.Name != name {
				continue
			}
			found = true
			props, _ := tool.InputSchema["properties"].(map[string]any)
			modeProp, ok := props["execution_mode"].(map[string]any)
			if !ok {
				t.Fatalf("MCP tool %s missing execution_mode schema property", name)
			}
			enumRaw, _ := modeProp["enum"].([]string)
			if len(enumRaw) != 2 || enumRaw[0] != "create_issue" || enumRaw[1] != "run_only" {
				t.Fatalf("MCP tool %s execution_mode enum = %#v, want [create_issue run_only]", name, enumRaw)
			}
		}
		if !found {
			t.Fatalf("MCP tool %s not listed in Chief scope", name)
		}
	}

	// 6. MCP calls forward execution_mode.
	calls = nil
	for _, tc := range []struct {
		name string
		args string
	}{
		{"baton_autopilot_create", `{"name":"Daily Digest","trigger_kind":"schedule","cron_expression":"0 9 * * *","execution_mode":"run_only","assignee_type":"agent","assignee_id":"` + agentID + `"}`},
		{"baton_autopilot_update", `{"autopilot_id":"` + apID + `","execution_mode":"create_issue"}`},
	} {
		resp := s.handleToolsCall(t.Context(), jsonRPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage("1"),
			Params:  json.RawMessage(`{"name":` + strconvQuote(tc.name) + `,"arguments":` + tc.args + `}`),
		})
		res, _ := resp.Result.(mcpCallToolResult)
		if res.IsError {
			t.Fatalf("MCP %s failed: %+v", tc.name, resp.Result)
		}
	}
	var sawMCPCreate, sawMCPUpdate bool
	for _, c := range calls {
		if c.method == http.MethodPost && c.path == "/api/autopilots" && strings.Contains(c.body, `"execution_mode":"run_only"`) {
			sawMCPCreate = true
		}
		if c.method == http.MethodPatch && c.path == "/api/autopilots/"+apID && strings.Contains(c.body, `"execution_mode":"create_issue"`) {
			sawMCPUpdate = true
		}
	}
	if !sawMCPCreate || !sawMCPUpdate {
		t.Fatalf("expected MCP create+update payloads with execution_mode, got calls=%+v", calls)
	}
}
