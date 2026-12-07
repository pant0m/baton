package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"baton/server/pkg/agent/runenv"
)

func marshalToolsListResult(t *testing.T, tools []mcpToolDefinition) []byte {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{"tools": tools})
	if err != nil {
		t.Fatalf("marshal tools/list result: %v", err)
	}
	return encoded
}

func mcpToolNames(tools []mcpToolDefinition) []string {
	out := make([]string, 0, len(tools))
	for _, tool := range tools {
		out = append(out, tool.Name)
	}
	return out
}

func TestMCPRoleToolLists(t *testing.T) {
	const tok = "bat_run_0123456789abcdef0123456789abcdef01234567"

	clearRunEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("BATON_RUN_ENV_FILE", "")
		t.Setenv("BATON_RUN_TOKEN", "")
		t.Setenv("BATON_RUN_SCOPE", "")
		t.Setenv("BATON_IS_CHIEF", "")
		t.Setenv("BATON_IS_SQUAD_LEADER", "")
		t.Setenv("BATON_WAKEUP_ID", "")
	}

	wantOrdinary := []string{
		"baton_plugin_data_put",
		"baton_plugin_data_delete",
		"baton_issue_aggregate",
		"baton_list_workspaces",
		"baton_list_issues",
		"baton_get_issue",
		"baton_download_attachment",
		"baton_create_issue",
		"baton_issue_dependencies",
		"baton_add_issue_dependency",
		"baton_remove_issue_dependency",
		"baton_move_issue",
		"baton_add_comment",
		"baton_list_roster",
		"baton_doc_edit",
		"baton_doc_history",
		"baton_doc_search",
		"baton_doc_comment_list",
		"baton_doc_comment_add",
		"baton_doc_get",
		"baton_doc_update",
		"baton_wakeup_schedule",
		"baton_wakeup_list",
		"baton_wakeup_cancel",
		"baton_peer_ask",
		"baton_peer_reply",
		"baton_issue_checkpoint",
		"baton_issue_property_list",
		"baton_issue_property_set",
		"baton_update_issue",
		"baton_doc_list",
		"baton_doc_create",
		"baton_doc_move",
		"baton_doc_restore",
		"baton_doc_folder_list",
		"baton_doc_folder_create",
		"baton_doc_folder_update",
		"baton_doc_folder_move",
		"baton_edit_issue_description",
		"baton_delete_issue",
		"baton_resolve_comment",
		"baton_list_issue_runs",
		"baton_get_issue_usage",
		"baton_react_issue",
		"baton_get_run",
		"baton_get_agent",
		"baton_project_list",
		"baton_project_get",
		"baton_project_progress",
		"baton_project_folder_list",
		"baton_label_list",
		"baton_workflow_list",
		"baton_workflow_get",
		"baton_list_members",
		"baton_search",
		"baton_list_issue_children",
		"baton_list_issue_pull_requests",
		"baton_project_activities",
		"baton_wakeup_update",
	}

	t.Run("sizes and exact membership per role", func(t *testing.T) {
		roles := []struct {
			name      string
			env       map[string]string
			wantCount int
			check     func(t *testing.T, names []string)
		}{
			{
				name:      "personal_login",
				env:       map[string]string{},
				wantCount: 129,
				check: func(t *testing.T, names []string) {
					if !slices.Equal(names, mcpToolNames(batonMCPTools())) {
						t.Fatalf("personal login tools mismatch")
					}
				},
			},
			{
				name:      "chief_of_staff_chat",
				env:       map[string]string{"BATON_RUN_TOKEN": tok, "BATON_RUN_SCOPE": "chat", "BATON_IS_CHIEF": "1"},
				wantCount: 129,
				check: func(t *testing.T, names []string) {
					if !slices.Equal(names, mcpToolNames(batonMCPTools())) {
						t.Fatalf("chief chat tools mismatch")
					}
				},
			},
			{
				name:      "chief_of_staff_issue",
				env:       map[string]string{"BATON_RUN_TOKEN": tok, "BATON_RUN_SCOPE": "issue", "BATON_IS_CHIEF": "1"},
				wantCount: 129,
			},
			{
				name:      "ordinary_issue_run",
				env:       map[string]string{"BATON_RUN_TOKEN": tok, "BATON_RUN_SCOPE": "issue"},
				wantCount: len(wantOrdinary),
				check: func(t *testing.T, names []string) {
					if !slices.Equal(names, wantOrdinary) {
						t.Fatalf("ordinary issue tools = %v (len %d), want %v (len %d)", names, len(names), wantOrdinary, len(wantOrdinary))
					}
				},
			},
			{
				name:      "ordinary_issue_wakeup_run",
				env:       map[string]string{"BATON_RUN_TOKEN": tok, "BATON_RUN_SCOPE": "issue", "BATON_WAKEUP_ID": "11111111-1111-4111-8111-111111111111"},
				wantCount: len(wantOrdinary) + 1,
				check: func(t *testing.T, names []string) {
					if !slices.Contains(names, "baton_wakeup_checkin") {
						t.Fatalf("wakeup issue run missing baton_wakeup_checkin")
					}
				},
			},
			{
				name:      "squad_leader_issue_run",
				env:       map[string]string{"BATON_RUN_TOKEN": tok, "BATON_RUN_SCOPE": "issue", "BATON_IS_SQUAD_LEADER": "1"},
				wantCount: len(wantOrdinary) + 1,
				check: func(t *testing.T, names []string) {
					if !slices.Contains(names, "baton_assign_issue") {
						t.Fatalf("squad leader run missing baton_assign_issue")
					}
					without := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == "baton_assign_issue" })
					if !slices.Equal(without, wantOrdinary) {
						t.Fatalf("squad leader tools minus baton_assign_issue = %v, want %v", without, wantOrdinary)
					}
				},
			},
			{
				name:      "squad_leader_issue_wakeup_run",
				env:       map[string]string{"BATON_RUN_TOKEN": tok, "BATON_RUN_SCOPE": "issue", "BATON_IS_SQUAD_LEADER": "1", "BATON_WAKEUP_ID": "11111111-1111-4111-8111-111111111111"},
				wantCount: len(wantOrdinary) + 2,
				check: func(t *testing.T, names []string) {
					if !slices.Contains(names, "baton_assign_issue") || !slices.Contains(names, "baton_wakeup_checkin") {
						t.Fatalf("squad leader wakeup run missing baton_assign_issue or baton_wakeup_checkin")
					}
				},
			},
			{
				name:      "read_only_chat",
				env:       map[string]string{"BATON_RUN_TOKEN": tok, "BATON_RUN_SCOPE": "chat"},
				wantCount: 47,
			},
			{
				name:      "chat_issue_creation",
				env:       map[string]string{"BATON_RUN_TOKEN": tok, "BATON_RUN_SCOPE": "chat_issue_creation"},
				wantCount: 48,
			},
		}

		for _, rc := range roles {
			clearRunEnv(t)
			for k, v := range rc.env {
				t.Setenv(k, v)
			}
			tools := availableMCPTools()
			raw := marshalToolsListResult(t, tools)
			t.Logf("role=%s count=%d bytes=%d", rc.name, len(tools), len(raw))
		}

		for _, rc := range roles {
			t.Run(rc.name, func(t *testing.T) {
				clearRunEnv(t)
				for k, v := range rc.env {
					t.Setenv(k, v)
				}
				tools := availableMCPTools()
				if len(tools) != rc.wantCount {
					t.Fatalf("%s count = %d, want %d", rc.name, len(tools), rc.wantCount)
				}
				if rc.check != nil {
					rc.check(t, mcpToolNames(tools))
				}
			})
		}
	})

	t.Run("run env file overlay rotates role dynamically", func(t *testing.T) {
		clearRunEnv(t)
		envPath := t.TempDir() + "/run.env"
		t.Setenv("BATON_RUN_ENV_FILE", envPath)

		if err := runenv.WriteAtomic(envPath, map[string]string{
			"BATON_RUN_TOKEN": tok,
			"BATON_RUN_SCOPE": "issue",
		}); err != nil {
			t.Fatal(err)
		}
		if got := len(availableMCPTools()); got != len(wantOrdinary) {
			t.Fatalf("ordinary from env file = %d, want %d", got, len(wantOrdinary))
		}

		if err := runenv.WriteAtomic(envPath, map[string]string{
			"BATON_RUN_TOKEN":       tok,
			"BATON_RUN_SCOPE":       "issue",
			"BATON_IS_SQUAD_LEADER": "1",
		}); err != nil {
			t.Fatal(err)
		}
		if got := len(availableMCPTools()); got != len(wantOrdinary)+1 {
			t.Fatalf("squad leader from env file = %d, want %d", got, len(wantOrdinary)+1)
		}
	})
}

func TestMCPWithheldToolsReturnActionableRoleError(t *testing.T) {
	cfgPath := testHome(t)
	backend := newMockMCPBackend(t)
	writeTestConfig(t, cfgPath, Config{
		ServerURL:   backend.server.URL,
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	const tok = "bat_run_0123456789abcdef0123456789abcdef01234567"
	t.Setenv("BATON_RUN_ENV_FILE", "")
	t.Setenv("BATON_RUN_TOKEN", tok)
	t.Setenv("BATON_API_URL", backend.server.URL)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)
	t.Setenv("BATON_RUN_SCOPE", "issue")
	t.Setenv("BATON_IS_CHIEF", "")
	t.Setenv("BATON_IS_SQUAD_LEADER", "")
	t.Setenv("BATON_WAKEUP_ID", "")

	h := startMCPServeHarness(t, Deps{Version: "1.5.0"})

	offered := make(map[string]bool)
	for _, tool := range availableMCPTools() {
		offered[tool.Name] = true
	}

	id := 1
	for _, tool := range batonMCPTools() {
		if offered[tool.Name] {
			continue
		}
		h.sendLineJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "tools/call",
			"params":  map[string]any{"name": tool.Name, "arguments": map[string]any{}},
		})
		id++
		errText, _ := decodeToolTextJSON(t, h.readLineJSON(t), true)
		if strings.Contains(strings.ToLower(errText), "unknown tool") {
			t.Fatalf("withheld tool %s returned unknown tool error: %q", tool.Name, errText)
		}
		if !strings.Contains(errText, tool.Name) || !strings.Contains(errText, "not available") || !strings.Contains(errText, "baton_") {
			t.Fatalf("withheld tool %s error = %q; want tool name, 'not available', and what to do instead", tool.Name, errText)
		}
	}

	// Squad leader also gets actionable error for Chief/member-only tools, but not Unknown tool.
	t.Setenv("BATON_IS_SQUAD_LEADER", "1")
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      999,
		"method":  "tools/call",
		"params":  map[string]any{"name": "baton_create_agent", "arguments": map[string]any{"name": "Bot"}},
	})
	leaderErr, _ := decodeToolTextJSON(t, h.readLineJSON(t), true)
	if !strings.Contains(leaderErr, "squad leader") || !strings.Contains(leaderErr, "not available") {
		t.Fatalf("squad leader withheld error = %q", leaderErr)
	}

	if len(backend.requests) != 0 {
		t.Fatalf("withheld tools made %d backend requests, want 0", len(backend.requests))
	}

	// Truly unknown tool still returns JSON-RPC InvalidParams ("Unknown tool: ...").
	h.sendLineJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      1000,
		"method":  "tools/call",
		"params":  map[string]any{"name": "baton_no_such_tool", "arguments": map[string]any{}},
	})
	unknownResp := h.readLineJSON(t)
	rpcErr, ok := unknownResp["error"].(map[string]any)
	if !ok || int(rpcErr["code"].(float64)) != jsonRPCInvalidParams || !strings.Contains(rpcErr["message"].(string), "Unknown tool: baton_no_such_tool") {
		t.Fatalf("expected JSON-RPC InvalidParams for unknown tool, got %v", unknownResp)
	}

	if err := h.closeAndWait(); err != nil {
		t.Fatal(err)
	}
}

func TestMCPPartialUseToolsDocumentRunRestrictions(t *testing.T) {
	byName := make(map[string]string)
	for _, tool := range batonMCPTools() {
		byName[tool.Name] = tool.Description
	}
	wantPhrases := map[string][]string{
		"baton_list_issues":            {"assignee_id", "personal login"},
		"baton_create_issue":           {"assignee_type", "depends_on", "attachment_ids", "squad leader"},
		"baton_add_issue_dependency":   {"bound issue", "squad leader"},
		"baton_remove_issue_dependency": {"bound issue", "squad leader"},
		"baton_move_issue":             {"bound issue", "review_summary"},
		"baton_assign_issue":           {"Squad leader", "sub-issues", "personal login"},
		"baton_add_comment":            {"bound issue", "squad leader", "[Name](mention://agent/<uuid>)"},
		"baton_wakeup_schedule":        {"bound issue", "chat"},
		"baton_wakeup_list":            {"bound issue", "chat"},
		"baton_wakeup_cancel":           {"own agent"},
		"baton_wakeup_update":           {"own agent"},
		"baton_peer_ask":                {"bound issue", "end this turn"},
		"baton_peer_reply":              {"bound issue"},
		"baton_issue_checkpoint":        {"bound issue"},
		"baton_issue_property_set":      {"bound issue"},
		"baton_update_issue":           {"own issue", "done checks"},
		"baton_edit_issue_description": {"bound issue"},
		"baton_delete_issue":           {"themselves created", "bound issue"},
		"baton_resolve_comment":        {"bound issue"},
		"baton_react_issue":            {"bound issue"},
	}
	for name, phrases := range wantPhrases {
		desc := byName[name]
		for _, p := range phrases {
			if !strings.Contains(desc, p) {
				t.Errorf("%s description %q missing %q", name, desc, p)
			}
		}
	}
}

