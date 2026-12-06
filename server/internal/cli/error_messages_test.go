package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientAPIErrorPreservesServerDetailsForCLIAndMCP(t *testing.T) {
	const (
		docID   = "11111111-1111-1111-1111-111111111111"
		agentID = "22222222-2222-2222-2222-222222222222"
		runID   = "33333333-3333-3333-3333-333333333333"
	)

	cases := []struct {
		name       string
		status     int
		response   string
		cliArgs    []string
		mcpTool    string
		mcpArgs    map[string]any
		wantExit   int
		wantSubstr []string
	}{
		{
			name:     "field shown for non-validation error code",
			status:   http.StatusForbidden,
			response: `{"error":{"code":"forbidden","field":"project_id","message":"run tokens cannot set project_id"}}`,
			cliArgs:  []string{"issue", "create", "--title", "Task", "--project", workspaceID},
			mcpTool:  "baton_create_issue",
			mcpArgs:  map[string]any{"title": "Task", "project_id": workspaceID},
			wantExit: ExitAuth,
			wantSubstr: []string{
				"[forbidden]",
				"(project_id)",
				"run tokens cannot set project_id",
			},
		},
		{
			name:     "issue stale_revision includes current revision and re-read command",
			status:   http.StatusConflict,
			response: `{"error":{"code":"stale_revision","message":"issue has been updated","current":{"title":"Latest","description":"Body","revision":7,"title_revision":2,"description_revision":5}}}`,
			cliArgs:  []string{"issue", "edit-description", "ALP-12", "--old", "a", "--new", "b", "--revision", "6"},
			mcpTool:  "baton_edit_issue_description",
			mcpArgs:  map[string]any{"issue": "ALP-12", "old_text": "a", "new_text": "b", "revision": 6},
			wantExit: ExitGeneral,
			wantSubstr: []string{
				"[stale_revision]",
				"current revision is 7",
				"description_revision 5",
				"baton issue get ALP-12",
				"baton_get_issue",
				"--revision 7",
			},
		},
		{
			name:     "comment stale_revision includes current revision and comment list command",
			status:   http.StatusConflict,
			response: `{"error":{"code":"stale_revision","message":"comment has been updated","current":{"body":"Updated comment","revision":4}}}`,
			cliArgs:  []string{"issue", "comment", "resolve", "ALP-12", docID},
			mcpTool:  "baton_resolve_comment",
			mcpArgs:  map[string]any{"issue": "ALP-12", "comment_id": docID, "resolved": true},
			wantExit: ExitGeneral,
			wantSubstr: []string{
				"[stale_revision]",
				"current revision is 4",
				"baton issue comment list ALP-12",
				"revision 4",
			},
		},
		{
			name:     "doc revision_conflict includes current_doc revision and doc get command",
			status:   http.StatusConflict,
			response: `{"error":{"code":"revision_conflict","message":"document has been updated by another actor","reason":""},"reason":"","current_doc":{"id":"` + docID + `","revision":9,"title":"Spec","content":" latest "}}`,
			cliArgs:  []string{"doc", "update", docID, "--expected-revision", "8", "--title", "New"},
			mcpTool:  "baton_doc_update",
			mcpArgs:  map[string]any{"doc_id": docID, "expected_revision": 8, "title": "New"},
			wantExit: ExitGeneral,
			wantSubstr: []string{
				"[revision_conflict]",
				"current revision is 9",
				"baton doc get " + docID,
				"baton_doc_get",
				"--expected-revision 9",
			},
		},
		{
			name:     "doc_edit_failed not_found explains exact passage copy",
			status:   http.StatusConflict,
			response: `{"error":{"code":"doc_edit_failed","message":"Read the document again and quote more context before retrying.","reason":"not_found"},"reason":"not_found","current_doc":{"id":"` + docID + `","revision":11,"title":"Spec","content":"actual text"}}`,
			cliArgs:  []string{"doc", "edit", docID, "--old", "missing quote", "--new", "replacement"},
			mcpTool:  "baton_doc_edit",
			mcpArgs:  map[string]any{"doc_id": docID, "old": "missing quote", "new": "replacement"},
			wantExit: ExitGeneral,
			wantSubstr: []string{
				"[doc_edit_failed]",
				"not_found",
				"does not occur",
				"current revision 11",
				"copy the exact passage",
				"baton doc get " + docID,
			},
		},
		{
			name:     "doc_edit_failed ambiguous explains quoting more context",
			status:   http.StatusConflict,
			response: `{"error":{"code":"doc_edit_failed","message":"Read the document again and quote more context before retrying.","reason":"ambiguous"},"reason":"ambiguous","current_doc":{"id":"` + docID + `","revision":12,"title":"Spec","content":"dup\ndup"}}`,
			cliArgs:  []string{"doc", "edit", docID, "--old", "dup", "--new", "unique"},
			mcpTool:  "baton_doc_edit",
			mcpArgs:  map[string]any{"doc_id": docID, "old": "dup", "new": "unique"},
			wantExit: ExitGeneral,
			wantSubstr: []string{
				"[doc_edit_failed]",
				"ambiguous",
				"current revision 12",
				"quote more",
				"context",
				"baton doc get " + docID,
			},
		},
		{
			name:   "busy_runs_require_action lists busy recipients and available actions",
			status: http.StatusConflict,
			response: `{"error":{"code":"busy_runs_require_action","message":"mentioned agents have active runs","details":{"busy_recipients":[` +
				`{"agent_id":"` + agentID + `","agent_name":"Backend Bot","run_id":"` + runID + `","status":"running","steerable":true,"engine_steerable":true}` +
				`]}}}`,
			cliArgs:  []string{"issue", "comment", "add", "ALP-12", "--body", "Please check"},
			mcpTool:  "baton_add_comment",
			mcpArgs:  map[string]any{"issue": "ALP-12", "body": "Please check"},
			wantExit: ExitGeneral,
			wantSubstr: []string{
				"[busy_runs_require_action]",
				"Backend Bot",
				agentID,
				runID,
				"running",
				"steerable=true",
				"steer",
				"queue",
				"restart",
				"ignore",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.response))
			}))
			defer srv.Close()

			cfgPath := testHome(t)
			t.Setenv("BATON_RUN_TOKEN", "")
			t.Setenv("BATON_RUN_ENV_FILE", "")
			writeTestConfig(t, cfgPath, Config{
				ServerURL:   srv.URL,
				Token:       testToken,
				WorkspaceID: workspaceID,
			})

			_, cliErr := runCLI(t.Context(), Deps{}, "", tc.cliArgs...)
			if cliErr == nil {
				t.Fatalf("expected CLI error, got nil")
			}
			if got := ExitCode(cliErr); got != tc.wantExit {
				t.Fatalf("ExitCode(%v) = %d, want %d", cliErr, got, tc.wantExit)
			}
			if strings.Contains(cliErr.Error(), "\n") {
				t.Fatalf("expected single-line API error, got %q", cliErr.Error())
			}
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(cliErr.Error(), sub) {
					t.Errorf("CLI error = %q, missing %q", cliErr.Error(), sub)
				}
			}

			mcpSrv := &mcpStdioServer{deps: Deps{}}
			rawArgs, err := json.Marshal(tc.mcpArgs)
			if err != nil {
				t.Fatal(err)
			}
			params, _ := json.Marshal(map[string]any{
				"name":      tc.mcpTool,
				"arguments": json.RawMessage(rawArgs),
			})
			rpcResp := mcpSrv.handleToolsCall(t.Context(), jsonRPCRequest{
				JSONRPC: "2.0",
				ID:      json.RawMessage("1"),
				Method:  "tools/call",
				Params:  params,
			})
			res, ok := rpcResp.Result.(mcpCallToolResult)
			if !ok || !res.IsError || len(res.Content) == 0 {
				t.Fatalf("expected MCP tool error result, got %+v", rpcResp)
			}
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(res.Content[0].Text, sub) {
					t.Errorf("MCP error = %q, missing %q", res.Content[0].Text, sub)
				}
			}
		})
	}
}

func TestRejectedRunTokenExplainsCauseAndStopInstruction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"unauthorized"}}`))
	}))
	defer srv.Close()

	testHome(t)
	runToken := "bat_run_" + strings.Repeat("d", 40)
	t.Setenv("BATON_RUN_ENV_FILE", "")
	t.Setenv("BATON_RUN_TOKEN", runToken)
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)

	_, err := runCLI(t.Context(), Deps{}, "", "issue", "list")
	if ExitCode(err) != ExitAuth {
		t.Fatalf("ExitCode(%v) = %d, want %d", err, ExitCode(err), ExitAuth)
	}
	for _, want := range []string{
		"the BATON_RUN_TOKEN value was rejected by the server",
		"finished",
		"cancelled",
		"stop calling Baton from this run",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("CLI error = %q, missing %q", err.Error(), want)
		}
	}

	mcpSrv := &mcpStdioServer{deps: Deps{}}
	rpcResp := mcpSrv.handleToolsCall(t.Context(), jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"baton_list_issues","arguments":{}}`),
	})
	res, ok := rpcResp.Result.(mcpCallToolResult)
	if !ok || !res.IsError || len(res.Content) == 0 {
		t.Fatalf("expected MCP error result, got %+v", rpcResp)
	}
	for _, want := range []string{
		"the BATON_RUN_TOKEN value was rejected by the server",
		"finished",
		"cancelled",
		"stop calling Baton from this run",
	} {
		if !strings.Contains(res.Content[0].Text, want) {
			t.Errorf("MCP error = %q, missing %q", res.Content[0].Text, want)
		}
	}
}

func TestUsageAndFlagParseErrorsShowUseLineHelpAndPlainTypes(t *testing.T) {
	testHome(t)
	cases := []struct {
		name       string
		args       []string
		wantSubstr []string
		forbid     []string
	}{
		{
			name: "int flag parse error hides strconv and shows example plus usage",
			args: []string{"issue", "list", "--limit", "1h"},
			wantSubstr: []string{
				`invalid argument "1h" for --limit`,
				"expected an integer",
				"--limit 10",
				"baton issue list [flags]",
				"baton issue list --help",
			},
			forbid: []string{"strconv."},
		},
		{
			name: "bool flag parse error shows true or false example",
			args: []string{"agent", "list", "--include-archived=maybe"},
			wantSubstr: []string{
				`invalid argument "maybe" for --include-archived`,
				"expected true or false",
				"--include-archived=true",
				"baton agent list [flags]",
				"baton agent list --help",
			},
			forbid: []string{"strconv."},
		},
		{
			name: "float flag parse error shows numeric example",
			args: []string{"doc", "move", "11111111-1111-1111-1111-111111111111", "--root", "--position", "top"},
			wantSubstr: []string{
				`invalid argument "top" for --position`,
				"expected a number",
				"--position 1.5",
				"baton doc move",
				"baton doc move --help",
			},
			forbid: []string{"strconv."},
		},
		{
			name: "missing positional argument shows use line and --help pointer",
			args: []string{"issue", "get"},
			wantSubstr: []string{
				"accepts 1 arg(s), received 0",
				"baton issue get <id|identifier> [flags]",
				"baton issue get --help",
			},
		},
		{
			name: "missing required flag shows use line and --help pointer",
			args: []string{"issue", "create"},
			wantSubstr: []string{
				`required flag(s) "title" not set`,
				"baton issue create",
				"baton issue create --help",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runCLI(t.Context(), Deps{}, "", tc.args...)
			if ExitCode(err) != ExitUsage {
				t.Fatalf("ExitCode(%v) = %d, want %d", err, ExitCode(err), ExitUsage)
			}
			text := err.Error()
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(text, sub) {
					t.Errorf("error = %q, missing %q", text, sub)
				}
			}
			for _, bad := range tc.forbid {
				if strings.Contains(text, bad) {
					t.Errorf("error = %q, must not contain %q", text, bad)
				}
			}
		})
	}
}

func TestEmptyUpdateCommandsListAcceptedFlags(t *testing.T) {
	testHome(t)
	const id = "11111111-1111-1111-1111-111111111111"
	cases := []struct {
		name      string
		args      []string
		wantFlags []string
	}{
		{
			name:      "agent update",
			args:      []string{"agent", "update", id},
			wantFlags: []string{"--name", "--instructions", "--runtime", "--model", "--thinking-level", "--clear-starters"},
		},
		{
			name:      "project update",
			args:      []string{"project", "update", id},
			wantFlags: []string{"--name", "--description", "--status", "--priority", "--lead-member", "--folder"},
		},
		{
			name:      "project resource update",
			args:      []string{"project", "resource", "update", id, id},
			wantFlags: []string{"--label", "--position", "--git-ref", "--mode", "--docker-image"},
		},
		{
			name:      "skill update",
			args:      []string{"skill", "update", id},
			wantFlags: []string{"--name", "--description", "--content", "--content-file"},
		},
		{
			name:      "squad update",
			args:      []string{"squad", "update", id},
			wantFlags: []string{"--name", "--description", "--instructions", "--mode", "--leader", "--member"},
		},
		{
			name:      "quick-action update",
			args:      []string{"quick-action", "update", id},
			wantFlags: []string{"--name", "--description", "--prompt", "--agent", "--squad", "--status", "--visibility"},
		},
		{
			name:      "label update",
			args:      []string{"label", "update", id},
			wantFlags: []string{"--name", "--color", "--description"},
		},
		{
			name:      "view update",
			args:      []string{"view", "update", id},
			wantFlags: []string{"--name", "--layout", "--filters", "--shared"},
		},
		{
			name:      "autopilot update",
			args:      []string{"autopilot", "update", id},
			wantFlags: []string{"--name", "--cron", "--timezone", "--payload-filter-path", "--project", "--title-template"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runCLI(t.Context(), Deps{}, "", tc.args...)
			if ExitCode(err) != ExitUsage {
				t.Fatalf("ExitCode(%v) = %d, want %d", err, ExitCode(err), ExitUsage)
			}
			if !strings.Contains(err.Error(), "provide at least one field to update") {
				t.Fatalf("error = %q, missing prefix", err.Error())
			}
			for _, flag := range tc.wantFlags {
				if !strings.Contains(err.Error(), flag) {
					t.Errorf("error = %q, missing flag %q", err.Error(), flag)
				}
			}
		})
	}
}

func TestFormatHintErrorsIncludeExampleAndRejectedValue(t *testing.T) {
	cfgPath := testHome(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	writeTestConfig(t, cfgPath, Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})
	const id = "11111111-1111-1111-1111-111111111111"

	cases := []struct {
		name       string
		args       []string
		wantSubstr []string
	}{
		{
			name: "done-check format",
			args: []string{"issue", "create", "--title", "Task", "--done-check", "pytest-only"},
			wantSubstr: []string{
				"--done-check",
				`"pytest-only"`,
				"NAME=COMMAND",
				"NAME:SECONDS=COMMAND",
				"go test ./...",
			},
		},
		{
			name: "plugin data key format",
			args: []string{"plugin", "data", "put", id, ".bad/key", "--value", `{"ok":true}`},
			wantSubstr: []string{
				`".bad/key"`,
				"letters, digits",
				"daily-report",
			},
		},
		{
			name: "plugin data value format",
			args: []string{"plugin", "data", "put", id, "report", "--value", "{not-json"},
			wantSubstr: []string{
				`"{not-json"`,
				"JSON object or array",
				`{"count":1}`,
			},
		},
		{
			name: "issue aggregate filters format",
			args: []string{"issue", "aggregate", "--filters", "status=todo"},
			wantSubstr: []string{
				"--filters",
				`"status=todo"`,
				"status_keys",
			},
		},
		{
			name: "view create filters format",
			args: []string{"view", "create", "--name", "My View", "--filters", "[]"},
			wantSubstr: []string{
				"--filters",
				`"[]"`,
				"status_keys",
			},
		},
		{
			name: "project workflow remap format",
			args: []string{"project", "workflow", "set", id, "--remap", "in_review_only"},
			wantSubstr: []string{
				"--remap",
				`"in_review_only"`,
				"from_status=to_status",
				"in_review=in_progress",
			},
		},
		{
			name: "wakeup condition requires wait-for",
			args: []string{"wakeup", "schedule", "--issue", "ALP-12", "--prompt", "Check", "--wait-status", "done"},
			wantSubstr: []string{
				"--wait-for is required for condition wakeups",
				`--wait-status="done"`,
				"issue-status",
				"--wait-for issue-status --wait-status done",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runCLI(t.Context(), Deps{}, "", tc.args...)
			if ExitCode(err) != ExitUsage {
				t.Fatalf("ExitCode(%v) = %d, want %d", err, ExitCode(err), ExitUsage)
			}
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("error = %q, missing %q", err.Error(), sub)
				}
			}
		})
	}
}

func findMCPToolSchema(t *testing.T, name string) mcpToolDefinition {
	t.Helper()
	for _, tool := range batonMCPTools() {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("MCP tool %q not found", name)
	return mcpToolDefinition{}
}

func mcpPropMap(t *testing.T, tool mcpToolDefinition, prop string) map[string]any {
	t.Helper()
	props, ok := tool.InputSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("%s has no properties map", tool.Name)
	}
	p, ok := props[prop].(map[string]any)
	if !ok {
		t.Fatalf("%s missing property %q", tool.Name, prop)
	}
	return p
}

func TestCLIHelpAndMCPSchemasMatchServerContracts(t *testing.T) {
	testHome(t)

	// 1. inbox list --tab help and baton_inbox_list enum do not offer "all".
	inboxHelp, err := runCLI(t.Context(), Deps{}, "", "inbox", "list", "--help")
	if err != nil {
		t.Fatalf("inbox list --help: %v", err)
	}
	if strings.Contains(inboxHelp, "archived, or all") {
		t.Errorf("inbox list --help still advertises 'all': %s", inboxHelp)
	}
	for _, tab := range []string{"inbox", "snoozed", "archived"} {
		if !strings.Contains(inboxHelp, tab) {
			t.Errorf("inbox list --help missing %q: %s", tab, inboxHelp)
		}
	}
	inboxTabProp := mcpPropMap(t, findMCPToolSchema(t, "baton_inbox_list"), "tab")
	if got, want := strings.Join(inboxTabProp["enum"].([]string), ","), "inbox,snoozed,archived"; got != want {
		t.Errorf("baton_inbox_list.tab enum = %q, want %q", got, want)
	}

	// 2. baton_view_create / baton_view_update layout enum lists all five server layouts.
	wantLayouts := "list,board,swimlane,table,gantt"
	for _, toolName := range []string{"baton_view_create", "baton_view_update"} {
		layoutProp := mcpPropMap(t, findMCPToolSchema(t, toolName), "layout")
		if got := strings.Join(layoutProp["enum"].([]string), ","); got != wantLayouts {
			t.Errorf("%s.layout enum = %q, want %q", toolName, got, wantLayouts)
		}
	}

	// 3. issue status --review-summary and baton_move_issue.review_summary state who may use it.
	statusHelp, err := runCLI(t.Context(), Deps{}, "", "issue", "status", "--help")
	if err != nil {
		t.Fatalf("issue status --help: %v", err)
	}
	for _, want := range []string{"personal login", "Chief of Staff", "--review-comment"} {
		if !strings.Contains(statusHelp, want) {
			t.Errorf("issue status --help missing %q: %s", want, statusHelp)
		}
	}
	moveSummaryDesc, _ := mcpPropMap(t, findMCPToolSchema(t, "baton_move_issue"), "review_summary")["description"].(string)
	for _, want := range []string{"personal login", "Chief of Staff", "review_comment_id"} {
		if !strings.Contains(moveSummaryDesc, want) {
			t.Errorf("baton_move_issue.review_summary description = %q, missing %q", moveSummaryDesc, want)
		}
	}

	// 4. baton_create_issue documents who may set assignee, project_id, and depends_on.
	createTool := findMCPToolSchema(t, "baton_create_issue")
	for _, prop := range []string{"project_id", "assignee_type", "assignee_id", "depends_on"} {
		desc, _ := mcpPropMap(t, createTool, prop)["description"].(string)
		if !strings.Contains(desc, "Chief of Staff") || !strings.Contains(desc, "squad leader") {
			t.Errorf("baton_create_issue.%s description = %q, must state who may set it", prop, desc)
		}
	}
}

func TestMCPToolParameterDescriptionsFormatsAndEnums(t *testing.T) {
	enumCases := []struct {
		tool string
		prop string
		want []string
	}{
		{"baton_create_issue", "priority", []string{"urgent", "high", "medium", "low", "none"}},
		{"baton_batch_update_issues", "priority", []string{"urgent", "high", "medium", "low", "none"}},
		{"baton_list_issue_runs", "status", []string{"queued", "claimed", "running", "completed", "failed", "cancelled"}},
		{"baton_create_agent", "thinking_level", []string{"", "off", "minimal", "low", "medium", "high", "xhigh", "max"}},
		{"baton_update_agent", "thinking_level", []string{"", "off", "minimal", "low", "medium", "high", "xhigh", "max"}},
		{"baton_copy_agent", "thinking_level", []string{"", "off", "minimal", "low", "medium", "high", "xhigh", "max"}},
		{"baton_project_create", "status", []string{"planned", "in_progress", "paused", "completed", "cancelled"}},
		{"baton_project_update", "status", []string{"planned", "in_progress", "paused", "completed", "cancelled"}},
	}
	for _, tc := range enumCases {
		prop := mcpPropMap(t, findMCPToolSchema(t, tc.tool), tc.prop)
		got, ok := prop["enum"].([]string)
		if !ok || strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%s.%s enum = %#v, want %#v", tc.tool, tc.prop, prop["enum"], tc.want)
		}
	}

	descCases := []struct {
		tool       string
		prop       string
		wantSubstr []string
	}{
		{"baton_doc_edit", "doc_id", []string{"UUID"}},
		{"baton_doc_history", "doc_id", []string{"UUID"}},
		{"baton_doc_history", "revision", []string{"1-based", "grouped"}},
		{"baton_doc_search", "query", []string{"document"}},
		{"baton_doc_comment_list", "doc_id", []string{"UUID"}},
		{"baton_doc_comment_list", "thread", []string{"UUID", "thread"}},
		{"baton_doc_comment_add", "doc_id", []string{"UUID"}},
		{"baton_doc_comment_add", "parent", []string{"UUID", "reply"}},
		{"baton_plugin_data_put", "key", []string{"1 to 64", "letters, digits"}},
		{"baton_plugin_data_put", "value", []string{"JSON object", "array of row objects"}},
		{"baton_plugin_data_delete", "key", []string{"1 to 64", "letters, digits"}},
		{"baton_issue_aggregate", "filters", []string{"status_keys"}},
		{"baton_issue_aggregate", "group_by", []string{"status", "type", "label", "assignee", "property:<uuid>"}},
		{"baton_create_issue", "status_key", []string{"baton_workflow_list"}},
		{"baton_move_issue", "status_key", []string{"baton_workflow_list"}},
		{"baton_batch_update_issues", "status_key", []string{"baton_workflow_list"}},
		{"baton_cancel_run", "run_id", []string{"UUID"}},
		{"baton_get_run", "run_id", []string{"UUID"}},
		{"baton_rerun_run", "run_id", []string{"UUID"}},
		{"baton_update_agent", "runtime_id", []string{"UUID", "none"}},
		{"baton_copy_agent", "runtime_id", []string{"UUID", "none"}},
		{"baton_squad_member_add", "role", []string{"role", "500"}},
		{"baton_label_create", "color", []string{"#RRGGBB"}},
		{"baton_label_update", "color", []string{"#RRGGBB"}},
		{"baton_inbox_snooze", "until", []string{"RFC 3339", "30m", "3h", "1d", "1w"}},
		{"baton_quick_action_create", "target_agent_id", []string{"UUID", "mutually exclusive"}},
		{"baton_quick_action_create", "target_squad_id", []string{"UUID", "mutually exclusive"}},
		{"baton_quick_action_create", "target_status_key", []string{"status", "baton_workflow_list"}},
		{"baton_quick_action_update", "target_agent_id", []string{"UUID", "null"}},
		{"baton_quick_action_update", "target_squad_id", []string{"UUID", "null"}},
		{"baton_autopilot_create", "cron_expression", []string{"5-field", "schedule"}},
		{"baton_autopilot_create", "timezone", []string{"IANA", "UTC"}},
		{"baton_autopilot_create", "payload_filter_path", []string{"webhook", "event"}},
		{"baton_autopilot_create", "payload_filter_value", []string{"payload_filter_path"}},
		{"baton_autopilot_update", "cron_expression", []string{"5-field"}},
		{"baton_autopilot_update", "timezone", []string{"IANA"}},
		{"baton_autopilot_update", "payload_filter_path", []string{"webhook", "event"}},
		{"baton_autopilot_update", "payload_filter_value", []string{"payload_filter_path"}},
		{"baton_project_workflow_set", "remap", []string{"baton_project_workflow_preview"}},
		{"baton_wakeup_update", "wakeup_id", []string{"UUID"}},
		{"baton_wakeup_update", "prompt", []string{"prompt"}},
		{"baton_wakeup_update", "delay_minutes", []string{"minutes"}},
		{"baton_wakeup_update", "fire_at", []string{"RFC 3339"}},
		{"baton_wakeup_update", "wake_now", []string{"immediately"}},
		{"baton_chat_history", "limit", []string{"1 to 200", "50"}},
		{"baton_chat_history", "before_turn_seq", []string{"next_before_turn_seq"}},
		{"baton_edit_issue_description", "revision", []string{"revision", "description_revision"}},
	}
	for _, tc := range descCases {
		prop := mcpPropMap(t, findMCPToolSchema(t, tc.tool), tc.prop)
		desc, _ := prop["description"].(string)
		for _, sub := range tc.wantSubstr {
			if !strings.Contains(desc, sub) {
				t.Errorf("%s.%s description = %q, missing %q", tc.tool, tc.prop, desc, sub)
			}
		}
	}
}


