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
