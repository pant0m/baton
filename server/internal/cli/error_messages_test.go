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
		name         string
		status       int
		response     string
		cliArgs      []string
		mcpTool      string
		mcpArgs      map[string]any
		wantExit     int
		wantSubstr   []string
		forbidSubstr []string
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
			forbidSubstr: []string{
				".;",
				"quote more",
				"context",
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
			forbidSubstr: []string{
				".;",
				"copy the exact passage",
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
			for _, bad := range tc.forbidSubstr {
				if strings.Contains(cliErr.Error(), bad) {
					t.Errorf("CLI error = %q, must not contain %q", cliErr.Error(), bad)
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
			for _, bad := range tc.forbidSubstr {
				if strings.Contains(res.Content[0].Text, bad) {
					t.Errorf("MCP error = %q, must not contain %q", res.Content[0].Text, bad)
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
			name: "plugin data missing --value flag",
			args: []string{"plugin", "data", "put", id, "report"},
			wantSubstr: []string{
				"--value is required",
				`--value '{"count":1}'`,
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

func TestCommandSuccessOutputsReportOutcomes(t *testing.T) {
	const (
		issue1ID = "11111111-1111-1111-1111-111111111111"
		issue2ID = "22222222-2222-2222-2222-222222222222"
		run1ID   = "33333333-3333-3333-3333-333333333333"
		run2ID   = "44444444-4444-4444-4444-444444444444"
		pluginID = "55555555-5555-5555-5555-555555555555"
		qaID     = "66666666-6666-6666-6666-666666666666"
	)

	t.Run("comment add table mode prints triggered runs and run inputs", func(t *testing.T) {
		var commentCall int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/api/issues/ALP-12/comments":
				commentCall++
				w.WriteHeader(http.StatusCreated)
				if commentCall == 1 {
					_, _ = w.Write([]byte(`{"comment":{"id":"c1","body":"Ping @bot"},"triggered_runs":[{"id":"` + run1ID + `","status":"queued"}],"run_inputs":[{"id":"in-1","run_id":"` + run2ID + `","kind":"steer","status":"queued"}]}`))
					return
				}
				_, _ = w.Write([]byte(`{"comment":{"id":"c2","body":"Plain note"},"triggered_runs":[],"run_inputs":[]}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		cfgPath := testHome(t)
		t.Setenv("BATON_RUN_ENV_FILE", "")
		writeTestConfig(t, cfgPath, Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})

		out, err := runCLI(t.Context(), Deps{}, "", "issue", "comment", "add", "ALP-12", "--body", "Ping @bot")
		if err != nil {
			t.Fatalf("comment add with runs: %v", err)
		}
		for _, sub := range []string{"Triggered runs:", run1ID, "queued", "Run inputs:", run2ID, "steer"} {
			if !strings.Contains(out, sub) {
				t.Errorf("comment add output = %q, missing %q", out, sub)
			}
		}

		outNone, err := runCLI(t.Context(), Deps{}, "", "issue", "comment", "add", "ALP-12", "--body", "Plain note")
		if err != nil {
			t.Fatalf("comment add without runs: %v", err)
		}
		if !strings.Contains(outNone, "Triggered runs: none") {
			t.Errorf("comment add output with empty runs = %q, want 'Triggered runs: none'", outNone)
		}
	})

	t.Run("issue batch update and baton_batch_update_issues print summary and skipped reasons", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost && r.URL.Path == "/api/issues/batch" {
				_, _ = w.Write([]byte(`{"updated_ids":[],"deleted_ids":[],"skipped":[{"id":"` + issue1ID + `","identifier":"ALP-1","reason":"review is required"},{"id":"` + issue2ID + `","identifier":"ALP-2","reason":"status not in workflow"}]}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		cfgPath := testHome(t)
		t.Setenv("BATON_RUN_ENV_FILE", "")
		writeTestConfig(t, cfgPath, Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})

		out, err := runCLI(t.Context(), Deps{}, "", "issue", "batch", "update", issue1ID, issue2ID, "--status", "done")
		if err != nil {
			t.Fatalf("issue batch update should exit 0 even when all skipped, got err=%v", err)
		}
		for _, sub := range []string{"Updated 0, skipped 2", "ALP-1", "review is required", "ALP-2", "status not in workflow"} {
			if !strings.Contains(out, sub) {
				t.Errorf("CLI batch update output = %q, missing %q", out, sub)
			}
		}

		mcpSrv := &mcpStdioServer{deps: Deps{}}
		params, _ := json.Marshal(map[string]any{
			"name":      "baton_batch_update_issues",
			"arguments": map[string]any{"issues": []string{issue1ID, issue2ID}, "status_key": "done"},
		})
		rpcResp := mcpSrv.handleToolsCall(t.Context(), jsonRPCRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params})
		res, ok := rpcResp.Result.(mcpCallToolResult)
		if !ok || res.IsError || len(res.Content) == 0 {
			t.Fatalf("expected MCP batch success result, got %+v", rpcResp)
		}
		for _, sub := range []string{"Updated 0, skipped 2", "ALP-1", "review is required", "ALP-2", "status not in workflow"} {
			if !strings.Contains(res.Content[0].Text, sub) {
				t.Errorf("MCP batch update output = %q, missing %q", res.Content[0].Text, sub)
			}
		}
	})

	t.Run("inbox batch actions report failing ID and applied count", func(t *testing.T) {
		for _, action := range []string{"read", "unread", "archive", "unarchive"} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost && r.URL.Path == "/api/inbox/00000000-0000-4000-8000-000000000001/"+action {
					_, _ = w.Write([]byte(`{"id":"00000000-0000-4000-8000-000000000001"}`))
					return
				}
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"inbox item not found"}}`))
			}))

			cfgPath := testHome(t)
			t.Setenv("BATON_RUN_ENV_FILE", "")
			writeTestConfig(t, cfgPath, Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})

			_, err := runCLI(t.Context(), Deps{}, "", "inbox", action, "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003")
			srv.Close()
			if ExitCode(err) != ExitNotFound {
				t.Fatalf("inbox %s ExitCode(%v) = %d, want %d", action, err, ExitCode(err), ExitNotFound)
			}
			for _, sub := range []string{"00000000-0000-4000-8000-000000000002", "1 of 3 applied", "inbox item not found"} {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("inbox %s error = %q, missing %q", action, err.Error(), sub)
				}
			}
		}
	})

	t.Run("plugin data put and delete confirm on stdout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				w.Header().Set("X-Baton-Removed", "1")
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()

		cfgPath := testHome(t)
		t.Setenv("BATON_RUN_ENV_FILE", "")
		writeTestConfig(t, cfgPath, Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})

		putOut, err := runCLI(t.Context(), Deps{}, "", "plugin", "data", "put", pluginID, "daily-report", "--value", `{"ok":true}`)
		if err != nil {
			t.Fatalf("plugin data put: %v", err)
		}
		if strings.TrimSpace(putOut) == "" || strings.Count(strings.TrimSpace(putOut), "\n") != 0 || !strings.Contains(putOut, "daily-report") {
			t.Errorf("plugin data put output = %q, expected one-line confirmation naming key", putOut)
		}

		delOut, err := runCLI(t.Context(), Deps{}, "", "plugin", "data", "delete", pluginID, "daily-report")
		if err != nil {
			t.Fatalf("plugin data delete: %v", err)
		}
		if strings.TrimSpace(delOut) == "" || strings.Count(strings.TrimSpace(delOut), "\n") != 0 || !strings.Contains(delOut, "daily-report") {
			t.Errorf("plugin data delete output = %q, expected one-line confirmation naming key", delOut)
		}

		putJSON, err := runCLI(t.Context(), Deps{}, "", "plugin", "data", "put", pluginID, "daily-report", "--value", `{"ok":true}`, "--output", "json")
		if err != nil {
			t.Fatalf("plugin data put --output json: %v", err)
		}
		var putPayload map[string]any
		if err := json.Unmarshal([]byte(putJSON), &putPayload); err != nil || putPayload["key"] != "daily-report" || putPayload["plugin_id"] != pluginID {
			t.Errorf("plugin data put --output json = %q (err=%v)", putJSON, err)
		}

		delJSON, err := runCLI(t.Context(), Deps{}, "", "plugin", "data", "delete", pluginID, "daily-report", "--output", "json")
		if err != nil {
			t.Fatalf("plugin data delete --output json: %v", err)
		}
		var delPayload map[string]any
		if err := json.Unmarshal([]byte(delJSON), &delPayload); err != nil || delPayload["key"] != "daily-report" || delPayload["deleted"] != true {
			t.Errorf("plugin data delete --output json = %q (err=%v)", delJSON, err)
		}
	})

	t.Run("plugin data delete says when no row was removed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Baton-Removed", "0")
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()
		writeTestConfig(t, testHome(t), Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})

		out, err := runCLI(t.Context(), Deps{}, "", "plugin", "data", "delete", pluginID, "missing-key")
		if err != nil || !strings.Contains(out, "nothing deleted") || strings.Contains(out, "Deleted plugin data") {
			t.Errorf("plugin data delete of a missing key = %q (err=%v), want a line saying nothing was deleted", out, err)
		}
		jsonOut, err := runCLI(t.Context(), Deps{}, "", "plugin", "data", "delete", pluginID, "missing-key", "--output", "json")
		var payload map[string]any
		if err != nil || json.Unmarshal([]byte(jsonOut), &payload) != nil || payload["deleted"] != false || payload["ok"] != true {
			t.Errorf("plugin data delete --output json = %q (err=%v), want ok true and deleted false", jsonOut, err)
		}
	})

	t.Run("quick-action run reports whether a run was queued when response tells it", func(t *testing.T) {
		var call int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			call++
			switch call {
			case 1:
				_, _ = w.Write([]byte(`{"comment_id":"c-1","moved_status_key":"in_review","run_queued":true,"triggered_runs":[{"id":"` + run1ID + `","status":"queued"}],"run_inputs":[{"id":"in-0","run_id":"` + run1ID + `","kind":"initial_comment"}]}`))
			case 2:
				_, _ = w.Write([]byte(`{"comment_id":"c-2","moved_status_key":"","run_queued":false,"triggered_runs":[],"run_inputs":[]}`))
			case 3:
				_, _ = w.Write([]byte(`{"comment_id":"c-2b","moved_status_key":"","run_queued":false,"triggered_runs":[],"run_inputs":[{"id":"in-1","run_id":"` + run2ID + `","kind":"steer"}]}`))
			case 4:
				_, _ = w.Write([]byte(`{"comment_id":"c-json","moved_status_key":"","run_queued":true,"triggered_runs":[{"id":"` + run1ID + `","status":"queued"}],"run_inputs":[]}`))
			default:
				_, _ = w.Write([]byte(`{"comment_id":"c-3","moved_status_key":"todo"}`))
			}
		}))
		defer srv.Close()

		cfgPath := testHome(t)
		t.Setenv("BATON_RUN_ENV_FILE", "")
		writeTestConfig(t, cfgPath, Config{ServerURL: srv.URL, Token: testToken, WorkspaceID: workspaceID})

		outQueued, err := runCLI(t.Context(), Deps{}, "", "quick-action", "run", qaID, "ALP-12")
		if err != nil {
			t.Fatalf("quick-action run queued: %v", err)
		}
		for _, sub := range []string{"comment c-1", "moved to in_review", "queued run " + run1ID} {
			if !strings.Contains(outQueued, sub) {
				t.Errorf("quick-action run queued output = %q, missing %q", outQueued, sub)
			}
		}

		outNoRun, err := runCLI(t.Context(), Deps{}, "", "quick-action", "run", qaID, "ALP-12")
		if err != nil {
			t.Fatalf("quick-action run no run: %v", err)
		}
		if !strings.Contains(outNoRun, "no run queued") {
			t.Errorf("quick-action run no-run output = %q, missing 'no run queued'", outNoRun)
		}

		outInput, err := runCLI(t.Context(), Deps{}, "", "quick-action", "run", qaID, "ALP-12")
		if err != nil {
			t.Fatalf("quick-action run input: %v", err)
		}
		for _, sub := range []string{"no run queued", "queued steer input for run " + run2ID} {
			if !strings.Contains(outInput, sub) {
				t.Errorf("quick-action run input output = %q, missing %q", outInput, sub)
			}
		}

		outJSON, err := runCLI(t.Context(), Deps{}, "", "quick-action", "run", qaID, "ALP-12", "--output", "json")
		if err != nil {
			t.Fatalf("quick-action run json: %v", err)
		}
		for _, sub := range []string{`"run_queued":true`, `"triggered_runs"`, run1ID, `"run_inputs"`} {
			if !strings.Contains(outJSON, sub) {
				t.Errorf("quick-action run json output = %q, missing %q", outJSON, sub)
			}
		}

		outLegacy, err := runCLI(t.Context(), Deps{}, "", "quick-action", "run", qaID, "ALP-12")
		if err != nil {
			t.Fatalf("quick-action run legacy: %v", err)
		}
		if outLegacy != "Ran quick action (comment c-3, moved to todo)\n" {
			t.Errorf("quick-action run legacy output = %q", outLegacy)
		}
	})
}

func TestMCPDecodeErrorsNameToolArgumentExpectedTypeAndAcceptedArgs(t *testing.T) {
	mcpSrv := &mcpStdioServer{deps: Deps{}}

	cases := []struct {
		name       string
		tool       string
		rawArgs    string
		wantSubstr []string
		forbid     []string
	}{
		{
			name:    "unknown argument on standard tool lists accepted arguments",
			tool:    "baton_get_issue",
			rawArgs: `{"issue_id":"ALP-12"}`,
			wantSubstr: []string{
				"baton_get_issue",
				`"issue_id"`,
				"accepted arguments: issue, workspace",
			},
			forbid: []string{"json: unknown field"},
		},
		{
			name:    "unknown argument on shared docArguments tool lists only that tool's accepted arguments",
			tool:    "baton_doc_search",
			rawArgs: `{"pattern":"hello"}`,
			wantSubstr: []string{
				"baton_doc_search",
				`"pattern"`,
				"accepted arguments: query, workspace",
			},
			forbid: []string{"json: unknown field", "doc_id", "replace_all", "parent"},
		},
		{
			name:    "unknown argument on zero-arg tool says it accepts no arguments",
			tool:    "baton_list_workspaces",
			rawArgs: `{"workspace":"acme"}`,
			wantSubstr: []string{
				"baton_list_workspaces",
				`"workspace"`,
				"accepts no arguments",
			},
			forbid: []string{"json: unknown field"},
		},
		{
			name:    "unknown field inside nested object lists accepted nested fields",
			tool:    "baton_wakeup_schedule",
			rawArgs: `{"condition":{"type":"issue_status","wait_status":"done"}}`,
			wantSubstr: []string{
				"baton_wakeup_schedule",
				`"wait_status"`,
				`"condition"`,
				"statuses",
			},
			forbid: []string{"json: unknown field"},
		},
		{
			name:    "wrong type for integer field",
			tool:    "baton_list_issues",
			rawArgs: `{"limit":"ten"}`,
			wantSubstr: []string{
				"baton_list_issues",
				`"limit"`,
				"integer",
				"string",
			},
			forbid: []string{"cannot unmarshal", "Go struct field"},
		},
		{
			name:    "wrong type for array of strings field",
			tool:    "baton_batch_update_issues",
			rawArgs: `{"issues":"ALP-1"}`,
			wantSubstr: []string{
				"baton_batch_update_issues",
				`"issues"`,
				"array of strings",
				"string",
			},
			forbid: []string{"cannot unmarshal", "Go struct field"},
		},
		{
			name:    "wrong type for array of objects field hides Go struct type name",
			tool:    "baton_create_issue",
			rawArgs: `{"title":"Task","done_checks":"go test ./..."}`,
			wantSubstr: []string{
				"baton_create_issue",
				`"done_checks"`,
				"array of objects",
				"string",
			},
			forbid: []string{"cannot unmarshal", "Go struct field", "issueDoneCheck", "cli."},
		},
		{
			name:    "non-object arguments value",
			tool:    "baton_update_agent",
			rawArgs: `["bad"]`,
			wantSubstr: []string{
				"baton_update_agent",
				"JSON object",
				"array",
			},
			forbid: []string{"cannot unmarshal", "interface {}"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params := []byte(`{"name":"` + tc.tool + `","arguments":` + tc.rawArgs + `}`)
			rpcResp := mcpSrv.handleToolsCall(t.Context(), jsonRPCRequest{
				JSONRPC: "2.0",
				ID:      json.RawMessage("1"),
				Method:  "tools/call",
				Params:  params,
			})
			res, ok := rpcResp.Result.(mcpCallToolResult)
			if !ok || !res.IsError || len(res.Content) == 0 {
				t.Fatalf("expected MCP decode error result, got %+v", rpcResp)
			}
			got := res.Content[0].Text
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(got, sub) {
					t.Errorf("decode error = %q, missing %q", got, sub)
				}
			}
			for _, bad := range tc.forbid {
				if strings.Contains(got, bad) {
					t.Errorf("decode error = %q, must not contain %q", got, bad)
				}
			}
		})
	}

	var dst struct {
		Issue string `json:"issue"`
	}
	if err := decodeToolArgs(json.RawMessage(`{"issue":}`), &dst); err == nil {
		t.Fatal("expected syntax error from decodeToolArgs")
	} else {
		var de *mcpArgDecodeError
		if !strings.Contains(formatMCPDecodeError("baton_get_issue", &mcpArgDecodeError{raw: json.RawMessage(`{"issue":}`), cause: err}), "malformed JSON") {
			t.Errorf("syntax decode error = %q", err.Error())
		}
		_ = de
	}
}

func TestWakeupScheduleWaitForTranslatesAllowedValuesToHyphenatedFlagSpelling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"validation","field":"condition.type","message":"invalid condition.type \"moon_phase\"; allowed values: issue_status, issue_assignee, issue_label, children_done, pull_request, run_finished, member_comment, periodic, review_decided"}}`))
	}))
	defer srv.Close()

	testHome(t)
	t.Setenv("BATON_RUN_ENV_FILE", "")
	t.Setenv("BATON_RUN_TOKEN", "bat_run_"+strings.Repeat("e", 40))
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)

	for _, rawFlag := range []string{"moon-phase", "moon_phase"} {
		_, err := runCLI(t.Context(), Deps{}, "", "wakeup", "schedule", "--issue", "ALP-12", "--prompt", "Check", "--wait-for", rawFlag)
		if err == nil {
			t.Fatalf("expected error for --wait-for %q", rawFlag)
		}
		got := err.Error()
		for _, want := range []string{
			"(--wait-for)",
			`invalid --wait-for "` + rawFlag + `"`,
			"issue-status",
			"issue-assignee",
			"issue-label",
			"children-done",
			"pull-request",
			"run-finished",
			"member-comment",
			"periodic",
			"review-decided",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("--wait-for %q error = %q, missing %q", rawFlag, got, want)
			}
		}
		for _, bad := range []string{"condition.type", "issue_status", "run_finished", "review_decided"} {
			if strings.Contains(got, bad) {
				t.Errorf("--wait-for %q error = %q, must not contain %q", rawFlag, got, bad)
			}
		}
	}
}

func TestMCPAssignIssueRepeatsRejectedAssigneeType(t *testing.T) {
	cfgPath := testHome(t)
	t.Setenv("BATON_RUN_ENV_FILE", "")
	t.Setenv("BATON_RUN_TOKEN", "")
	writeTestConfig(t, cfgPath, Config{
		ServerURL:   "http://127.0.0.1:1",
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	mcpSrv := &mcpStdioServer{deps: Deps{}}
	rpcResp := mcpSrv.handleToolsCall(t.Context(), jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"baton_assign_issue","arguments":{"issue":"ALP-12","assignee_type":"bot"}}`),
	})
	res, ok := rpcResp.Result.(mcpCallToolResult)
	if !ok || !res.IsError || len(res.Content) == 0 {
		t.Fatalf("expected MCP error result, got %+v", rpcResp)
	}
	got := res.Content[0].Text
	for _, want := range []string{`"bot"`, "member", "agent", "squad", "none"} {
		if !strings.Contains(got, want) {
			t.Errorf("baton_assign_issue error = %q, missing %q", got, want)
		}
	}
}




