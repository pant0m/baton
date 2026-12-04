package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestIssueDetailCompletionCLIAndMCP(t *testing.T) {
	wsID := uuid.NewString()
	meID := uuid.NewString()
	targetID := uuid.NewString()
	agentID := uuid.NewString()
	runID := uuid.NewString()

	type recorded struct {
		method string
		path   string
		query  string
		body   string
	}
	var calls []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		calls = append(calls, recorded{r.Method, r.URL.Path, r.URL.RawQuery, buf.String()})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/me":
			_, _ = w.Write([]byte(`{"user":{"id":"` + meID + `","name":"Alice"},"workspaces":[{"id":"` + wsID + `","slug":"acme","name":"Acme","role":"owner"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/members":
			_, _ = w.Write([]byte(`{"members":[{"user_id":"` + meID + `","name":"Alice","role":"owner"},{"user_id":"` + targetID + `","name":"Bob","role":"member"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents":
			_, _ = w.Write([]byte(`{"agents":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/squads":
			_, _ = w.Write([]byte(`{"squads":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/BAT-1":
			_, _ = w.Write([]byte(`{"id":"i1","identifier":"BAT-1","title":"Root","description":"Body","status_key":"in_progress","priority":"high","subscriber_ids":["` + meID + `","` + targetID + `"],"reactions":[{"emoji":"👍","count":2,"actors":[],"reacted_by_me":true}],"duplicates":[{"id":"i2","identifier":"BAT-2","title":"Dup Task","status_key":"cancelled"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/BAT-1/dependencies":
			_, _ = w.Write([]byte(`{"waiting_on":[],"blocking":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/BAT-1/reactions":
			_, _ = w.Write([]byte(`{"reactions":[{"emoji":"👍","count":1,"actors":[],"reacted_by_me":true}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/issues/BAT-1/reactions/👍":
			_, _ = w.Write([]byte(`{"reactions":[]}`))
		case r.Method == http.MethodPut && (r.URL.Path == "/api/issues/BAT-1/subscribers/"+targetID || r.URL.Path == "/api/issues/BAT-1/subscribers/"+meID):
			_, _ = w.Write([]byte(`{"user_id":"` + targetID + `","subscribed":true,"subscriber_ids":["` + meID + `","` + targetID + `"]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/issues/BAT-1/subscribers/"+targetID:
			_, _ = w.Write([]byte(`{"user_id":"` + targetID + `","subscribed":false,"subscriber_ids":["` + meID + `"]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/BAT-1/runs":
			if r.URL.Query().Get("include_descendants") == "true" {
				_, _ = w.Write([]byte(`{"runs":[{"id":"` + runID + `","status":"completed","trigger_kind":"assign","agent_id":"` + agentID + `","issue_identifier":"BAT-2","issue_title":"Subtask","total_tokens":500,"cost_usd":0.12,"created_at":"2026-01-01T00:00:00Z"}]}`))
			} else {
				_, _ = w.Write([]byte(`{"runs":[{"id":"` + runID + `","status":"completed","trigger_kind":"assign","agent_id":"` + agentID + `","created_at":"2026-01-01T00:00:00Z"}]}`))
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/BAT-1/usage":
			_, _ = w.Write([]byte(`{"totals":{"run_count":2,"retry_count":0,"input_tokens":300,"output_tokens":200,"cache_read_tokens":0,"cache_write_tokens":0,"total_tokens":500,"cost_usd":0.12,"cost_missing_runs":0},"by_agent":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"unexpected route ` + r.Method + " " + r.URL.Path + `"}}`))
		}
	}))
	defer srv.Close()

	t.Setenv("BATON_HOME", t.TempDir())
	t.Setenv("BATON_API_URL", srv.URL)
	t.Setenv("BATON_RUN_TOKEN", "bat_run_0123456789abcdef0123456789abcdef01234567")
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

	// 1. baton issue get shows reverse duplicates and reactions in human output.
	getOut := runCLI("issue", "get", "BAT-1")
	if !strings.Contains(getOut, "BAT-2") || !strings.Contains(getOut, "👍 2") {
		t.Fatalf("issue get output = %q, want reverse duplicate BAT-2 and reaction 👍 2", getOut)
	}

	// 2. baton issue react add & --remove
	reactOut := runCLI("issue", "react", "BAT-1", "👍")
	if !strings.Contains(reactOut, "👍") {
		t.Fatalf("issue react output = %q", reactOut)
	}
	runCLI("issue", "react", "BAT-1", "👍", "--remove")

	// 3. baton issue subscribers list / add / remove / me
	subsOut := runCLI("issue", "subscribers", "list", "BAT-1")
	if !strings.Contains(subsOut, "Alice") || !strings.Contains(subsOut, "Bob") {
		t.Fatalf("subscribers list output = %q", subsOut)
	}
	runCLI("issue", "subscribers", "add", "BAT-1", targetID)
	runCLI("issue", "subscribers", "remove", "BAT-1", targetID)

	// "me" resolves via /api/me under a personal login config.
	t.Run("subscribers add me with personal token", func(subT *testing.T) {
		subT.Setenv("BATON_RUN_TOKEN", "")
		subT.Setenv("BATON_API_URL", "")
		subT.Setenv("BATON_WORKSPACE_ID", "")
		if err := saveConfig(Config{
			ServerURL:   srv.URL,
			Token:       "bat_0123456789abcdef0123456789abcdef01234567",
			WorkspaceID: wsID,
		}); err != nil {
			subT.Fatalf("saveConfig: %v", err)
		}
		var out, errBuf bytes.Buffer
		cmd := NewRootCmd(Deps{Out: &out, Err: &errBuf})
		cmd.SetArgs([]string{"issue", "subscribers", "add", "BAT-1", "me"})
		if err := cmd.Execute(); err != nil {
			subT.Fatalf("baton issue subscribers add BAT-1 me failed: %v (stderr=%s)", err, errBuf.String())
		}
	})

	// 4. baton issue runs --include-descendants shows ISSUE column; default does not.
	defaultRunsOut := runCLI("issue", "runs", "BAT-1")
	if strings.Contains(defaultRunsOut, "ISSUE") {
		t.Fatalf("default issue runs should not show ISSUE column: %q", defaultRunsOut)
	}
	descRunsOut := runCLI("issue", "runs", "BAT-1", "--include-descendants")
	if !strings.Contains(descRunsOut, "ISSUE") || !strings.Contains(descRunsOut, "BAT-2") {
		t.Fatalf("descendant issue runs output = %q, want ISSUE column and BAT-2", descRunsOut)
	}

	// Verify recorded HTTP calls included expected paths & queries.
	wantDeletePath := "/api/issues/BAT-1/reactions/" + "👍"
	var sawPostReact, sawDelReact, sawDescRuns bool
	for _, c := range calls {
		if c.method == http.MethodPost && c.path == "/api/issues/BAT-1/reactions" && strings.Contains(c.body, "👍") {
			sawPostReact = true
		}
		if c.method == http.MethodDelete && (c.path == wantDeletePath || c.path == "/api/issues/BAT-1/reactions/"+url.PathEscape("👍")) {
			sawDelReact = true
		}
		if c.method == http.MethodGet && c.path == "/api/issues/BAT-1/runs" && strings.Contains(c.query, "include_descendants=true") {
			sawDescRuns = true
		}
	}
	if !sawPostReact || !sawDelReact || !sawDescRuns {
		t.Fatalf("missing expected HTTP calls: postReact=%v delReact=%v descRuns=%v (calls=%+v)", sawPostReact, sawDelReact, sawDescRuns, calls)
	}

	// 5. MCP tools: Chief of Staff (or issue scope) succeeds for write & read tools.
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "1")
	s := &mcpStdioServer{deps: Deps{}}

	callMCP := func(name string, args map[string]any) mcpCallToolResult {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
		resp := s.handleToolsCall(t.Context(), jsonRPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage("1"),
			Params:  params,
		})
		res, _ := resp.Result.(mcpCallToolResult)
		return res
	}

	if res := callMCP("baton_react_issue", map[string]any{"issue": "BAT-1", "emoji": "👍"}); res.IsError {
		t.Fatalf("baton_react_issue failed: %+v", res)
	}
	if res := callMCP("baton_react_issue", map[string]any{"issue": "BAT-1", "emoji": "👍", "remove": true}); res.IsError {
		t.Fatalf("baton_react_issue remove failed: %+v", res)
	}
	if res := callMCP("baton_manage_issue_subscriber", map[string]any{"issue": "BAT-1", "user_id": targetID, "subscribed": true}); res.IsError {
		t.Fatalf("baton_manage_issue_subscriber add failed: %+v", res)
	}
	if res := callMCP("baton_manage_issue_subscriber", map[string]any{"issue": "BAT-1", "user_id": targetID, "subscribed": false}); res.IsError {
		t.Fatalf("baton_manage_issue_subscriber remove failed: %+v", res)
	}
	if res := callMCP("baton_list_issue_runs", map[string]any{"issue": "BAT-1", "include_descendants": true}); res.IsError || !strings.Contains(res.Content[0].Text, "BAT-2") {
		t.Fatalf("baton_list_issue_runs include_descendants = %+v", res)
	}
	if res := callMCP("baton_get_issue_usage", map[string]any{"issue": "BAT-1", "include_descendants": true}); res.IsError || !strings.Contains(res.Content[0].Text, `"total_tokens":500`) && !strings.Contains(res.Content[0].Text, `"total_tokens": 500`) {
		t.Fatalf("baton_get_issue_usage = %+v", res)
	}

	// 6. Read-only chat scope rejects write tools, allows read tools.
	t.Setenv("BATON_IS_CHIEF", "")
	for _, tool := range []string{"baton_react_issue", "baton_manage_issue_subscriber"} {
		res := callMCP(tool, map[string]any{"issue": "BAT-1", "emoji": "👍", "user_id": targetID, "subscribed": true})
		if !res.IsError || !strings.Contains(res.Content[0].Text, "read-only chat scope") {
			t.Fatalf("%s should fail in read-only chat scope, got %+v", tool, res)
		}
	}
	if res := callMCP("baton_get_issue_usage", map[string]any{"issue": "BAT-1", "include_descendants": true}); res.IsError {
		t.Fatalf("baton_get_issue_usage should succeed in read-only chat scope, got %+v", res)
	}
}
