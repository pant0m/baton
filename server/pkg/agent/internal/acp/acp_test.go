//go:build unix

package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

func writeMockACPPython(t *testing.T, name, scriptBody string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), name)
	content := "#!/usr/bin/env python3\nimport json, os, sys, time\n" + scriptBody + "\n"
	if err := os.WriteFile(bin, []byte(content), 0o700); err != nil {
		t.Fatalf("write mock script: %v", err)
	}
	return bin
}

func TestACPFullLifecyclePermissionsAndUnknownRequest(t *testing.T) {
	t.Parallel()
	logFile := filepath.Join(t.TempDir(), "requests.jsonl")
	bin := writeMockACPPython(t, "kimi", `
log_path = `+jsonQuote(logFile)+`

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def record(obj):
    with open(log_path, "a", encoding="utf-8") as f:
        f.write(json.dumps(obj) + "\n")

sys.stdout.write("Kimi ACP server starting...\n")
sys.stdout.flush()

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    record(msg)
    method = msg.get("method", "")
    req_id = msg.get("id")
    if method == "initialize":
        send({
            "jsonrpc": "2.0",
            "id": req_id,
            "result": {
                "protocolVersion": 1,
                "agentCapabilities": {
                    "loadSession": True,
                    "mcpCapabilities": {"http": True, "sse": False}
                }
            }
        })
    elif method == "session/new":
        send({"jsonrpc": "2.0", "id": req_id, "result": {"sessionId": "sess-acp-1"}})
    elif method == "session/set_model":
        send({"jsonrpc": "2.0", "id": req_id, "result": {}})
    elif method == "session/prompt":
        # Send an unknown server request and a permission request before completing!
        send({"jsonrpc": "2.0", "id": 9001, "method": "custom/unknown_ping", "params": {}})
        unknown_reply = json.loads(sys.stdin.readline())
        record({"server_saw_unknown_reply": unknown_reply})

        send({
            "jsonrpc": "2.0",
            "id": 9002,
            "method": "session/request_permission",
            "params": {
                "sessionId": "sess-acp-1",
                "options": [
                    {"optionId": "reject-1", "kind": "reject_once"},
                    {"optionId": "allow-1", "kind": "allow_once"}
                ]
            }
        })
        perm_reply = json.loads(sys.stdin.readline())
        record({"server_saw_perm_reply": perm_reply})

        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": "sess-acp-1",
                "update": {"sessionUpdate": "agent_thought_chunk", "content": {"type": "text", "text": "thinking first"}}
            }
        })
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": "sess-acp-1",
                "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "Hello"}}
            }
        })
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": "sess-acp-1",
                "update": {
                    "sessionUpdate": "tool_call",
                    "toolCallId": "tc-1",
                    "title": "ReadFile(README.md)",
                    "status": "in_progress",
                    "rawInput": {"path": "README.md"}
                }
            }
        })
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": "sess-acp-1",
                "update": {
                    "sessionUpdate": "tool_call_update",
                    "toolCallId": "tc-1",
                    "status": "completed",
                    "content": [{"type": "content", "content": {"type": "text", "text": "file contents"}}]
                }
            }
        })
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {
                "sessionId": "sess-acp-1",
                "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "World"}}
            }
        })
        send({
            "jsonrpc": "2.0",
            "id": req_id,
            "result": {
                "stopReason": "end_turn",
                "usage": {
                    "inputTokens": 120,
                    "outputTokens": 30,
                    "cachedReadTokens": 20,
                    "totalTokens": 150
                }
            }
        })
        break
`)

	adapter := New(bin, Config{
		Kind:           agent.KindKimi,
		Args:           []string{"acp"},
		ListModelsArgs: []string{"--list-models"},
	})

	sess, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(),
		Prompt:  "do task",
		Model:   "kimi-k2",
		Timeout: 10 * time.Second,
		BatonEnv: agent.BatonRunEnv{
			CLIPath:  "/usr/local/bin/baton",
			APIURL:   "http://127.0.0.1:8080",
			RunToken: "secret-run-token-xyz",
		},
		WorkspaceMCP: []protocol.MCPServerConfig{
			{Name: "remote_http", Transport: "http", URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer mcp-tok"}},
			{Name: "remote_sse_dropped", Transport: "sse", URL: "https://example.com/sse"},
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	var events []agent.Event
	var usages []protocol.UsageSnapshot
	var sessionIDs []string

	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range sess.Events() {
			events = append(events, ev)
		}
	}()
	for u := range sess.Usage() {
		usages = append(usages, u)
	}
	for sid := range sess.SessionID() {
		sessionIDs = append(sessionIDs, sid)
	}
	<-done

	res, err := sess.Wait()
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if res.Outcome != "completed" || res.SessionID != "sess-acp-1" || res.FinalText != "World" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(sessionIDs) != 1 || sessionIDs[0] != "sess-acp-1" {
		t.Fatalf("sessionIDs = %v", sessionIDs)
	}
	if len(usages) == 0 {
		t.Fatal("expected usage snapshot")
	}
	lastUsage := usages[len(usages)-1]
	// 120 raw input + 30 output == 150 totalTokens -> cacheRead (20) subtracted from inputTokens = 100!
	if lastUsage.InputTokens != 100 || lastUsage.OutputTokens != 30 || lastUsage.CacheReadTokens != 20 {
		t.Fatalf("unexpected usage normalization: %+v", lastUsage)
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	logStr := string(rawLog)
	if !strings.Contains(logStr, `"-32601"`) && !strings.Contains(logStr, `-32601`) {
		t.Fatalf("expected -32601 reply to unknown server request, got log:\n%s", logStr)
	}
	if !strings.Contains(logStr, `"optionId": "allow-1"`) {
		t.Fatalf("expected allow-1 permission selection, got log:\n%s", logStr)
	}
	if !strings.Contains(logStr, `"remote_http"`) || strings.Contains(logStr, `"remote_sse_dropped"`) {
		t.Fatalf("expected MCP capability filtering (http kept, sse dropped), got log:\n%s", logStr)
	}
}

func TestRefusedColdResumeUsesFullContext(t *testing.T) {
	t.Parallel()
	bin := writeMockACPPython(t, "qodercli", `
def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

mode = os.environ.get("TEST_RESUME_MODE", "reject")

for raw in sys.stdin:
    msg = json.loads(raw)
    m = msg.get("method", "")
    rid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": rid, "result": {"protocolVersion": 1, "agentCapabilities": {"loadSession": True}}})
    elif m == "session/load":
        if mode == "reject":
            send({"jsonrpc": "2.0", "id": rid, "error": {"code": -32000, "message": "Session expired-id not found"}})
        else:
            # Emit history replay BEFORE answering session/load; client must drop it!
            send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "resumed-1", "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "STALE_HISTORY_DO_NOT_EMIT"}}}})
            send({"jsonrpc": "2.0", "id": rid, "result": {"sessionId": "resumed-1"}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": rid, "result": {"sessionId": "fresh-session-1"}})
    elif m == "session/prompt":
        sid = msg["params"]["sessionId"]
        if mode == "reject" and "complete context" not in msg["params"]["prompt"][0]["text"]:
            send({"jsonrpc":"2.0","id":rid,"error":{"code":-32000,"message":"fresh session received only delta"}})
            break
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "FreshAnswer"}}}})
        send({"jsonrpc": "2.0", "id": rid, "result": {"stopReason": "end_turn"}})
        break
`)

	adapter := New(bin, Config{
		Kind:         agent.KindQoder,
		Args:         []string{"--yolo", "--acp"},
		ResumeMethod: "session/load",
	})

	// Case 1: session/load rejected -> automatic fallback to session/new!
	sess1, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:     t.TempDir(),
		SessionID:   "expired-id",
		FreshPrompt: func() string { return "complete context" },
		Prompt:      "hi",
		EnvVars:     map[string]string{"TEST_RESUME_MODE": "reject"},
		Timeout:     10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	res1, err := drainEventsForTest(sess1)
	if err != nil || res1.Outcome != "completed" || res1.SessionID != "fresh-session-1" || res1.FinalText != "FreshAnswer" {
		t.Fatalf("fallback result = %+v, err=%v", res1, err)
	}

	// Case 2: session/load succeeds and replays history -> history dropped!
	sess2, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:   t.TempDir(),
		SessionID: "resumed-1",
		Prompt:    "hi",
		EnvVars:   map[string]string{"TEST_RESUME_MODE": "ok"},
		Timeout:   10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start 2: %v", err)
	}
	res2, err := drainEventsForTest(sess2)
	if err != nil || res2.Outcome != "completed" || res2.SessionID != "resumed-1" || res2.FinalText != "FreshAnswer" {
		t.Fatalf("resumed result = %+v, err=%v", res2, err)
	}
	if strings.Contains(res2.FinalText, "STALE_HISTORY") {
		t.Fatalf("history replay leaked into final text: %q", res2.FinalText)
	}
}

func TestACPSteerAndCancel(t *testing.T) {
	t.Parallel()
	cancelLog := filepath.Join(t.TempDir(), "cancel.log")
	bin := writeMockACPPython(t, "hermes", `
def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

mode = os.environ.get("TEST_MODE", "steer")
prompt_count = 0

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    m = msg.get("method", "")
    rid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": rid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": rid, "result": {"sessionId": "s-steer"}})
    elif m == "session/cancel":
        with open(`+jsonQuote(cancelLog)+`, "w", encoding="utf-8") as f:
            f.write("cancelled:" + msg["params"]["sessionId"])
        sys.exit(0)
    elif m == "session/prompt":
        prompt_count += 1
        text = msg["params"]["prompt"][0]["text"]
        if mode == "cancel":
            send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s-steer", "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "working..."}}}})
            continue
        if prompt_count == 1:
            time.sleep(0.25)
            send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s-steer", "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "FirstPart"}}}})
            send({"jsonrpc": "2.0", "id": rid, "result": {"stopReason": "end_turn"}})
        else:
            send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s-steer", "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "Steered:" + text}}}})
            send({"jsonrpc": "2.0", "id": rid, "result": {"stopReason": "end_turn"}})
            break
`)

	adapter := New(bin, Config{
		Kind: agent.KindHermes,
		Args: []string{"acp"},
	})

	// Test mid-turn Steer (queued follow-up prompt)
	sess, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(),
		Prompt:  "start",
		EnvVars: map[string]string{"TEST_MODE": "steer"},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	steerable, ok := sess.(agent.SteerableSession)
	if !ok {
		t.Fatal("expected SteerableSession")
	}
	<-steerable.Ready()
	outcome, err := steerable.Steer(context.Background(), "steer-1", "extra instruction")
	if err != nil || outcome != agent.SteerDelivered {
		t.Fatalf("Steer = %v, %v", outcome, err)
	}
	res, err := drainEventsForTest(sess)
	if err != nil || res.Outcome != "completed" || !strings.Contains(res.FinalText, "Steered:extra instruction") {
		t.Fatalf("steered result = %+v, err=%v", res, err)
	}

	// Test Cancel sends session/cancel
	sessCancel, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir: t.TempDir(),
		Prompt:  "hang",
		EnvVars: map[string]string{"TEST_MODE": "cancel"},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	<-sessCancel.(agent.SteerableSession).Ready()
	time.Sleep(80 * time.Millisecond)
	sessCancel.Cancel()
	resCancel, err := drainEventsForTest(sessCancel)
	if err != nil || resCancel.Outcome != "cancelled" {
		t.Fatalf("cancel result = %+v, err=%v", resCancel, err)
	}
	cancelData, _ := os.ReadFile(cancelLog)
	if string(cancelData) != "cancelled:s-steer" {
		t.Fatalf("expected session/cancel notification, got %q", string(cancelData))
	}
}

func TestACPListModelsAndGenerateDraft(t *testing.T) {
	t.Parallel()
	bin := writeMockACPPython(t, "kimi", `
if sys.argv[1:] == ["models", "--json"]:
    sys.stdout.write(json.dumps({
        "defaultModel": "moonshot/kimi-k2",
        "models": [
            {"id": "kimi-k2", "selector": "moonshot/kimi-k2", "provider": "moonshot", "name": "Kimi K2", "reasoning": True, "contextWindow": 131072}
        ]
    }) + "\n")
    sys.exit(0)

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for raw in sys.stdin:
    msg = json.loads(raw)
    m = msg.get("method", "")
    rid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": rid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": rid, "result": {"sessionId": "draft-1"}})
    elif m == "session/prompt":
        draft_json = json.dumps({
            "name": "Reviewer",
            "description": "Code reviewer",
            "instructions": "Review PRs carefully.",
            "suggested_skill_ids": []
        })
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "draft-1", "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": draft_json}}}})
        send({"jsonrpc": "2.0", "id": rid, "result": {"stopReason": "end_turn"}})
        break
`)

	adapter := New(bin, Config{
		Kind:           agent.KindKimi,
		Args:           []string{"acp"},
		ListModelsArgs: []string{"models", "--json"},
	})

	modelsResp, err := adapter.ListModels(t.Context(), agent.ListModelsOptions{})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if modelsResp.DefaultModel != "moonshot/kimi-k2" || len(modelsResp.Models) != 1 || modelsResp.Models[0].ID != "moonshot/kimi-k2" {
		t.Fatalf("unexpected ListModels response: %+v", modelsResp)
	}

	draftResp, err := adapter.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: "create a code reviewer"})
	if err != nil {
		t.Fatalf("GenerateDraft: %v", err)
	}
	if draftResp.Name != "Reviewer" {
		t.Fatalf("unexpected draft: %+v", draftResp)
	}
}

func drainEventsForTest(s agent.Session) (agent.Result, error) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range s.Events() {
		}
	}()
	for range s.Usage() {
	}
	for range s.SessionID() {
	}
	<-done
	return s.Wait()
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
