package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestChiefOpsCLICommands(t *testing.T) {
	wsID := uuid.NewString()
	chatID := uuid.NewString()
	wakeupID := uuid.NewString()
	agentID := uuid.NewString()
	skillA := uuid.NewString()
	skillB := uuid.NewString()
	squadID := uuid.NewString()
	memberID := uuid.NewString()
	runID := uuid.NewString()
	viewID := uuid.NewString()
	inboxID := uuid.NewString()
	apID := uuid.NewString()
	commentID := uuid.NewString()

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
		case r.Method == http.MethodGet && r.URL.Path == "/api/chats/"+chatID+"/messages":
			_, _ = w.Write([]byte(`{"chat_id":"` + chatID + `","messages":[{"id":"m1","turn_seq":1,"role":"user","author_name":"Alice","body":"hi","created_at":"2026-01-01T00:00:00Z"}],"next_before_turn_seq":null}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/wakeups/"+wakeupID+"/checkin":
			_, _ = w.Write([]byte(`{"wakeup_id":"` + wakeupID + `","run_id":"` + runID + `","silent":true,"note":"quiet"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/issues/BAT-1/description":
			_, _ = w.Write([]byte(`{"id":"i1","identifier":"BAT-1","title":"T","description":"new","status_key":"todo","priority":"medium","revision":2}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/issues/BAT-1":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/BAT-1/duplicate":
			_, _ = w.Write([]byte(`{"id":"i1","identifier":"BAT-1","title":"T","status_key":"canceled","priority":"medium"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/BAT-1/runs":
			_, _ = w.Write([]byte(`{"runs":[{"id":"` + runID + `","status":"failed","trigger_kind":"assign","agent_id":"` + agentID + `","created_at":"2026-01-01T00:00:00Z"}]}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/issues/BAT-1/comments/"+commentID+"/resolve":
			_, _ = w.Write([]byte(`{"id":"` + commentID + `","body":"resolved"}`))
		case r.Method == http.MethodPost && (r.URL.Path == "/api/runs/"+runID+"/cancel" || r.URL.Path == "/api/runs/"+runID+"/retry"):
			_, _ = w.Write([]byte(`{"id":"` + runID + `","status":"cancelled","trigger_kind":"assign","agent_id":"` + agentID + `","created_at":"2026-01-01T00:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/runs/"+runID:
			_, _ = w.Write([]byte(`{"id":"` + runID + `","status":"completed","trigger_kind":"assign","agent_id":"` + agentID + `","created_at":"2026-01-01T00:00:00Z","evidence":"checked","evidence_checks":2}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents/"+agentID+"/skills":
			_, _ = w.Write([]byte(`{"skills":[{"skill_id":"` + skillA + `","name":"skill-a","enabled":true,"description":"A"}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/agents/"+agentID+"/skills/"+skillA:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPut && r.URL.Path == "/api/agents/"+agentID+"/skills/"+skillB:
			_, _ = w.Write([]byte(`{"skill_id":"` + skillB + `","enabled":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/skills":
			_, _ = w.Write([]byte(`{"skills":[{"id":"` + skillA + `","name":"deploy-check","description":"Deploy verification"},{"id":"` + skillB + `","name":"other","description":"Unrelated"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/squads/"+squadID:
			_, _ = w.Write([]byte(`{"squad":{"id":"` + squadID + `","name":"Core","mode":"leader_dispatch","leader_agent_id":"` + agentID + `","members":[{"member_type":"agent","member_id":"` + agentID + `","role":"Lead","is_leader":true}]}}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/squads/"+squadID:
			_, _ = w.Write([]byte(`{"squad":{"id":"` + squadID + `","name":"Core","mode":"leader_dispatch","leader_agent_id":"` + agentID + `","members":[{"member_type":"agent","member_id":"` + agentID + `","role":"Lead","is_leader":true},{"member_type":"agent","member_id":"` + memberID + `","role":"QA","is_leader":false}]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issue-views/"+viewID:
			_, _ = w.Write([]byte(`{"id":"` + viewID + `","name":"High","layout":"list","shared":false,"filters":{"priority":"high","status_key":["todo"]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues":
			_, _ = w.Write([]byte(`{"issues":[{"id":"i1","identifier":"BAT-1","title":"T","status_key":"todo","priority":"high"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/inbox/count":
			_, _ = w.Write([]byte(`{"unread_count":3}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/inbox/"+inboxID+"/snooze":
			_, _ = w.Write([]byte(`{"id":"` + inboxID + `"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/autopilots/"+apID+"/trigger":
			_, _ = w.Write([]byte(`{"id":"aprun-1","status":"triggered"}`))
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
	t.Setenv("BATON_CHAT_ID", chatID)
	t.Setenv("BATON_WAKEUP_ID", wakeupID)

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

	if out := runCLI("chat", "history", "--limit", "10", "--output", "json"); !strings.Contains(out, `"turn_seq": 1`) && !strings.Contains(out, `"turn_seq":1`) {
		t.Fatalf("chat history out = %s", out)
	}
	if out := runCLI("wakeup", "checkin", "--note", "quiet"); !strings.Contains(out, `"silent"`) {
		t.Fatalf("wakeup checkin out = %s", out)
	}
	runCLI("issue", "edit-description", "BAT-1", "--old", "old", "--new", "new", "--revision", "1", "--output", "json")
	runCLI("issue", "edit-description", "BAT-1", "--old", "old", "--new", "new", "--description-revision", "3", "--output", "json")
	editBodies := []string{}
	for _, c := range calls {
		if c.path == "/api/issues/BAT-1/description" {
			editBodies = append(editBodies, c.body)
		}
	}
	if len(editBodies) != 2 || !strings.Contains(editBodies[0], `"revision":1`) || !strings.Contains(editBodies[1], `"description_revision":3`) || strings.Contains(editBodies[1], `"revision"`) {
		t.Fatalf("edit-description bodies = %v", editBodies)
	}
	runCLI("issue", "delete", "BAT-1", "--output", "json")
	runCLI("issue", "duplicate", "BAT-1", "BAT-2", "--output", "json")
	runCLI("issue", "runs", "BAT-1", "--status", "failed", "--output", "json")
	runCLI("comment", "resolve", "BAT-1", commentID, "--output", "json")
	runCLI("run", "cancel", runID, "--output", "json")
	runCLI("run", "rerun", runID, "--output", "json")
	if out := runCLI("run", "show", runID); !strings.Contains(out, "EVIDENCE") || !strings.Contains(out, "checked (2)") {
		t.Fatalf("run show out = %s", out)
	}
	if out := runCLI("run", "show", runID, "--output", "json"); !strings.Contains(out, `"evidence":"checked"`) {
		t.Fatalf("run show json = %s", out)
	}
	runCLI("agent", "skills", "set", agentID, "--skill", skillB, "--output", "json")
	if out := runCLI("skill", "search", "deploy", "--output", "json"); !strings.Contains(out, "deploy-check") || strings.Contains(out, "other") {
		t.Fatalf("skill search out = %s", out)
	}
	runCLI("squad", "member", "add", squadID, "--type", "agent", "--id", memberID, "--role", "QA", "--output", "json")
	runCLI("view", "issues", viewID, "--output", "json")
	if out := runCLI("inbox", "count", "--output", "json"); !strings.Contains(out, `"unread_count"`) {
		t.Fatalf("inbox count out = %s", out)
	}
	runCLI("inbox", "snooze", inboxID, "--until", "2026-06-01T00:00:00Z", "--output", "json")
	runCLI("autopilot", "trigger", apID, "--output", "json")

	// Verify MCP chief_ops tool calls reject read-only chat scope for write tools and allow baton_chat_history / baton_wakeup_checkin.
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "")
	s := &mcpStdioServer{deps: Deps{}}
	resp := s.handleToolsCall(t.Context(), jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Params:  json.RawMessage(`{"name":"baton_autopilot_create","arguments":{"name":"x","trigger_kind":"schedule"}}`),
	})
	res, _ := resp.Result.(mcpCallToolResult)
	if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "read-only chat scope") {
		t.Fatalf("expected read-only chat scope rejection for baton_autopilot_create, got %+v", resp.Result)
	}
	respOK := s.handleToolsCall(t.Context(), jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("2"),
		Params:  json.RawMessage(`{"name":"baton_chat_history","arguments":{"limit":10}}`),
	})
	resOK, _ := respOK.Result.(mcpCallToolResult)
	if resOK.IsError || len(resOK.Content) == 0 || !strings.Contains(resOK.Content[0].Text, chatID) {
		t.Fatalf("expected baton_chat_history success, got %+v", respOK.Result)
	}
	respRun := s.handleToolsCall(t.Context(), jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("3"),
		Params:  json.RawMessage(`{"name":"baton_get_run","arguments":{"run_id":"` + runID + `"}}`),
	})
	resRun, _ := respRun.Result.(mcpCallToolResult)
	if resRun.IsError || len(resRun.Content) == 0 || !regexp.MustCompile(`"evidence":\s*"checked"`).MatchString(resRun.Content[0].Text) {
		t.Fatalf("expected baton_get_run to return the evidence level, got %+v", respRun.Result)
	}

	// Ensure view issues sent the expected filter query string.
	foundViewIssues := false
	for _, c := range calls {
		if c.method == http.MethodGet && c.path == "/api/issues" && strings.Contains(c.query, "priority=high") && strings.Contains(c.query, "status_key=todo") {
			foundViewIssues = true
		}
	}
	if !foundViewIssues {
		t.Fatalf("expected GET /api/issues with view filters, got calls: %+v", calls)
	}
}

func TestChiefExpandedCLIAndMCPCommands(t *testing.T) {
	wsID := uuid.NewString()
	issue1ID := uuid.NewString()
	issue2ID := uuid.NewString()
	projID := uuid.NewString()
	resID := uuid.NewString()
	wfID := uuid.NewString()
	srcAgentID := uuid.NewString()
	newAgentID := uuid.NewString()
	skillID := uuid.NewString()
	labelID := uuid.NewString()
	inboxA := uuid.NewString()
	inboxB := uuid.NewString()
	wakeupID := uuid.NewString()
	fixedNow := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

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
		case r.Method == http.MethodGet && r.URL.Path == "/api/workspace":
			_, _ = w.Write([]byte(`{"id":"` + wsID + `","name":"Acme","slug":"acme","issue_prefix":"ACM","role":"owner"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/members":
			_, _ = w.Write([]byte(`{"members":[{"user_id":"u1","name":"Alice","role":"owner"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/search":
			_, _ = w.Write([]byte(`{"query":"deploy","results":[{"kind":"issue","id":"` + issue1ID + `","title":"Deploy fix","subtitle":"ACM-1 · todo","issue_identifier":"ACM-1"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/ACM-1":
			_, _ = w.Write([]byte(`{"id":"` + issue1ID + `","identifier":"ACM-1","title":"Parent"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/ACM-1/children":
			_, _ = w.Write([]byte(`{"issues":[{"id":"` + issue2ID + `","identifier":"ACM-2","title":"Child","status_key":"todo","priority":"medium"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/issues/ACM-1/pull-requests":
			_, _ = w.Write([]byte(`{"pull_requests":[{"id":"pr-1","provider":"github","repository":"org/repo","number":42,"state":"open","title":"Fix bug","url":"https://github.com/org/repo/pull/42"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/issues/batch":
			_, _ = w.Write([]byte(`{"updated_ids":["` + issue1ID + `","` + issue2ID + `"],"deleted_ids":[],"skipped":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents/"+srcAgentID:
			_, _ = w.Write([]byte(`{"id":"` + srcAgentID + `","name":"Reviewer","description":"Reviews code","instructions":"Check tests","model":"gpt-5","thinking_level":"high","max_concurrency":2,"visibility":"workspace","tool_details_visibility":"restricted","conversation_starters":[{"label":"Review PR","prompt":"Review latest PR"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/agents":
			_, _ = w.Write([]byte(`{"id":"` + newAgentID + `","name":"Reviewer Copy","description":"Reviews code","model":"gpt-5"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents/"+srcAgentID+"/skills":
			_, _ = w.Write([]byte(`{"skills":[{"skill_id":"` + skillID + `","name":"lint","enabled":true}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents/"+newAgentID+"/skills":
			_, _ = w.Write([]byte(`{"skills":[]}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/agents/"+newAgentID+"/skills/"+skillID:
			_, _ = w.Write([]byte(`{"skill_id":"` + skillID + `","enabled":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/"+projID+"/activities":
			_, _ = w.Write([]byte(`{"activities":[{"id":"a1","issue_identifier":"ACM-1","action":"status_changed","created_at":"2026-06-01T00:00:00Z","issue_title":"Parent"}]}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/projects/"+projID+"/resources/"+resID:
			_, _ = w.Write([]byte(`{"id":"` + resID + `","project_id":"` + projID + `","kind":"repository","label":"Renamed","ref":{"url":"https://github.com/org/repo","git_ref":"main"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/projects/"+projID+"/resources/"+resID:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/"+projID+"/workflow-preview":
			_, _ = w.Write([]byte(`{"missing":[{"status_key":"in_review","issue_count":2}]}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/projects/"+projID+"/workflow":
			_, _ = w.Write([]byte(`{"id":"` + projID + `","name":"Core","status":"in_progress","workflow_id":"` + wfID + `"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/autopilots/cron-preview":
			_, _ = w.Write([]byte(`{"valid":true,"next_runs":["2026-06-02T09:00:00+08:00"]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/autopilots":
			_, _ = w.Write([]byte(`{"id":"ap-1","name":"Webhook","trigger_kind":"webhook","enabled":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/inbox":
			_, _ = w.Write([]byte(`{"items":[{"id":"` + inboxA + `","kind":"assigned","issue_identifier":"ACM-1","title":"Unread","read_at":null,"items_count":3},{"id":"` + inboxB + `","kind":"mention","issue_identifier":"ACM-2","title":"Already read","read_at":"2026-06-01T09:00:00Z"}]}`))
		case r.Method == http.MethodPost && (r.URL.Path == "/api/inbox/"+inboxA+"/read" || r.URL.Path == "/api/inbox/"+inboxB+"/read" ||
			r.URL.Path == "/api/inbox/"+inboxA+"/snooze" || r.URL.Path == "/api/inbox/"+inboxB+"/snooze"):
			_, _ = w.Write([]byte(`{"id":"ok"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/wakeups/"+wakeupID:
			_, _ = w.Write([]byte(`{"id":"` + wakeupID + `","status":"pending","kind":"time","fire_at":"2026-06-01T11:00:00Z","agent_id":"` + srcAgentID + `","prompt":"Updated prompt"}`))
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

	deps := Deps{Now: func() time.Time { return fixedNow }}
	runCLI := func(args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		d := deps
		d.Out = &out
		d.Err = &errBuf
		cmd := NewRootCmd(d)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("baton %s failed: %v (stderr=%s)", strings.Join(args, " "), err, errBuf.String())
		}
		return out.String()
	}

	if out := runCLI("workspace", "get", "--output", "json"); !strings.Contains(out, `"issue_prefix": "ACM"`) && !strings.Contains(out, `"issue_prefix":"ACM"`) {
		t.Fatalf("workspace get = %s", out)
	}
	if out := runCLI("member", "list", "--output", "json"); !strings.Contains(out, `"Alice"`) {
		t.Fatalf("member list = %s", out)
	}
	if out := runCLI("search", "deploy", "--category", "issue", "--limit", "5", "--output", "json"); !strings.Contains(out, `"ACM-1"`) {
		t.Fatalf("search = %s", out)
	}
	if out := runCLI("issue", "children", "ACM-1", "--output", "json"); !strings.Contains(out, `"ACM-2"`) {
		t.Fatalf("issue children = %s", out)
	}
	if out := runCLI("issue", "pull-requests", "ACM-1", "--output", "json"); !strings.Contains(out, `"org/repo"`) {
		t.Fatalf("issue pull-requests = %s", out)
	}
	if out := runCLI("issue", "batch", "update", "ACM-1", issue2ID, "--status", "in_progress", "--priority", "high", "--add-label", labelID, "--output", "json"); !strings.Contains(out, issue1ID) {
		t.Fatalf("issue batch update = %s", out)
	}
	if out := runCLI("agent", "copy", srcAgentID, "--name", "Reviewer Copy", "--output", "json"); !strings.Contains(out, newAgentID) {
		t.Fatalf("agent copy = %s", out)
	}
	copiedRestricted := false
	for _, c := range calls {
		if c.method == http.MethodPost && c.path == "/api/agents" && strings.Contains(c.body, `"tool_details_visibility":"restricted"`) {
			copiedRestricted = true
		}
	}
	if !copiedRestricted {
		t.Fatalf("agent copy did not preserve restricted tool_details_visibility: %+v", calls)
	}
	if out := runCLI("project", "activities", projID, "--output", "json"); !strings.Contains(out, `"status_changed"`) {
		t.Fatalf("project activities = %s", out)
	}
	runCLI("project", "resource", "update", projID, resID, "--label", "Renamed", "--git-ref", "main", "--output", "json")
	runCLI("project", "resource", "remove", projID, resID, "--output", "json")
	if out := runCLI("project", "workflow", "preview", projID, "--workflow", wfID, "--output", "json"); !strings.Contains(out, `"in_review"`) {
		t.Fatalf("project workflow preview = %s", out)
	}
	runCLI("project", "workflow", "set", projID, "--workflow", wfID, "--remap", "in_review=in_progress", "--output", "json")
	if out := runCLI("autopilot", "cron-preview", "--expr", "0 9 * * *", "--timezone", "Asia/Shanghai", "--output", "json"); !strings.Contains(out, `"valid"`) {
		t.Fatalf("autopilot cron-preview = %s", out)
	}
	runCLI("autopilot", "create", "--name", "Webhook", "--trigger", "webhook", "--payload-filter-path", "action", "--payload-filter-value", "opened", "--output", "json")
	if out := runCLI("inbox", "list", "--unread", "--output", "json"); !strings.Contains(out, inboxA) || strings.Contains(out, inboxB) {
		t.Fatalf("inbox list --unread should exclude read items, got %s", out)
	}
	if out := runCLI("inbox", "list"); !strings.Contains(out, "COUNT") || !regexp.MustCompile(`ACM-1\s+3\s`).MatchString(out) {
		t.Fatalf("inbox list table should show how many notifications each issue row holds, got %s", out)
	}
	if out := runCLI("inbox", "read", inboxA, inboxB, "--output", "json"); !strings.Contains(out, `"items"`) {
		t.Fatalf("inbox multi-id read = %s", out)
	}
	runCLI("inbox", "snooze", inboxA, inboxB, "--until", "3h", "--output", "json")
	if out := runCLI("wakeup", "update", wakeupID, "--prompt", "Updated prompt", "--delay-minutes", "60", "--output", "json"); !strings.Contains(out, "Updated prompt") {
		t.Fatalf("wakeup update = %s", out)
	}

	// Verify relative snooze duration computed 2026-06-01T13:00:00Z and payload filter fields were sent.
	var sawSnooze3h, sawFilter, sawCopiedSkill, sawBatchResolved bool
	for _, c := range calls {
		if c.method == http.MethodPost && c.path == "/api/inbox/"+inboxA+"/snooze" && strings.Contains(c.body, "2026-06-01T13:00:00Z") {
			sawSnooze3h = true
		}
		if c.method == http.MethodPost && c.path == "/api/autopilots" && strings.Contains(c.body, `"payload_filter_path":"action"`) && strings.Contains(c.body, `"payload_filter_value":"opened"`) {
			sawFilter = true
		}
		if c.method == http.MethodPut && c.path == "/api/agents/"+newAgentID+"/skills/"+skillID {
			sawCopiedSkill = true
		}
		if c.method == http.MethodPost && c.path == "/api/issues/batch" && strings.Contains(c.body, issue1ID) && strings.Contains(c.body, issue2ID) {
			sawBatchResolved = true
		}
	}
	if !sawSnooze3h || !sawFilter || !sawCopiedSkill || !sawBatchResolved {
		t.Fatalf("missing expected requests: snooze3h=%v filter=%v copiedSkill=%v batchResolved=%v", sawSnooze3h, sawFilter, sawCopiedSkill, sawBatchResolved)
	}

	// Verify new MCP tools in Chief scope vs read-only chat scope.
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "1")
	s := &mcpStdioServer{deps: deps}
	for _, tc := range []struct {
		name string
		args string
		want string
	}{
		{"baton_get_workspace", `{}`, `"ACM"`},
		{"baton_list_members", `{}`, `"Alice"`},
		{"baton_search", `{"query":"deploy","category":"issue"}`, `"ACM-1"`},
		{"baton_list_issue_children", `{"issue":"ACM-1"}`, `"ACM-2"`},
		{"baton_list_issue_pull_requests", `{"issue":"ACM-1"}`, `"org/repo"`},
		{"baton_batch_update_issues", `{"issues":["ACM-1","` + issue2ID + `"],"status_key":"in_progress"}`, issue1ID},
		{"baton_copy_agent", `{"source_agent_id":"` + srcAgentID + `","name":"Reviewer Copy"}`, newAgentID},
		{"baton_project_activities", `{"project_id":"` + projID + `"}`, `"status_changed"`},
		{"baton_project_resource_update", `{"project_id":"` + projID + `","resource_id":"` + resID + `","label":"Renamed"}`, `"Renamed"`},
		{"baton_project_resource_remove", `{"project_id":"` + projID + `","resource_id":"` + resID + `"}`, `"removed"`},
		{"baton_project_workflow_preview", `{"project_id":"` + projID + `","workflow_id":"` + wfID + `"}`, `"in_review"`},
		{"baton_project_workflow_set", `{"project_id":"` + projID + `","workflow_id":"` + wfID + `","remap":{"in_review":"in_progress"}}`, wfID},
		{"baton_autopilot_cron_preview", `{"expr":"0 9 * * *","timezone":"Asia/Shanghai"}`, `"valid"`},
		{"baton_inbox_list", `{"unread_only":true}`, inboxA},
		{"baton_inbox_snooze", `{"item_id":"` + inboxA + `","until":"1d"}`, `"ok"`},
		{"baton_wakeup_update", `{"wakeup_id":"` + wakeupID + `","delay_minutes":30}`, `"Updated prompt"`},
	} {
		resp := s.handleToolsCall(t.Context(), jsonRPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage("1"),
			Params:  json.RawMessage(`{"name":` + strconvQuote(tc.name) + `,"arguments":` + tc.args + `}`),
		})
		res, _ := resp.Result.(mcpCallToolResult)
		if res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, tc.want) {
			t.Fatalf("MCP %s failed: %+v", tc.name, resp.Result)
		}
	}

	// Non-Chief read-only chat scope MUST block Chief-only tools (baton_get_workspace, baton_batch_update_issues, baton_copy_agent)
	// while still allowing read-only tools (baton_list_members, baton_search).
	t.Setenv("BATON_IS_CHIEF", "")
	for _, blocked := range []string{"baton_get_workspace", "baton_batch_update_issues", "baton_copy_agent", "baton_project_workflow_set"} {
		resp := s.handleToolsCall(t.Context(), jsonRPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage("2"),
			Params:  json.RawMessage(`{"name":` + strconvQuote(blocked) + `,"arguments":{}}`),
		})
		res, _ := resp.Result.(mcpCallToolResult)
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "read-only chat scope") {
			t.Fatalf("expected read-only chat scope block for %s, got %+v", blocked, resp.Result)
		}
	}
	okResp := s.handleToolsCall(t.Context(), jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage("3"),
		Params:  json.RawMessage(`{"name":"baton_list_members","arguments":{}}`),
	})
	okRes, _ := okResp.Result.(mcpCallToolResult)
	if okRes.IsError || len(okRes.Content) == 0 || !strings.Contains(okRes.Content[0].Text, "Alice") {
		t.Fatalf("expected baton_list_members allowed in read-only chat scope, got %+v", okResp.Result)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
