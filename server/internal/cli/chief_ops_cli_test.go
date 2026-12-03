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
	runCLI("issue", "delete", "BAT-1", "--output", "json")
	runCLI("issue", "duplicate", "BAT-1", "BAT-2", "--output", "json")
	runCLI("issue", "runs", "BAT-1", "--status", "failed", "--output", "json")
	runCLI("comment", "resolve", "BAT-1", commentID, "--output", "json")
	runCLI("run", "cancel", runID, "--output", "json")
	runCLI("run", "rerun", runID, "--output", "json")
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
