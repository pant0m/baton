//go:build unix

package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

// replyScripts make every engine's CLI print, in its own dialect, the same
// reply: thinking "plan", text "Hello", one successful tool call "call-1"
// returning "done", then text "Bye".
var replyScripts = map[string]string{
	"pi": `/bin/cat >/dev/null
cat <<'EOF'
{"type":"session","id":"s1"}
{"type":"message_start","message":{"role":"assistant","provider":"p","model":"m"}}
{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"plan"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"Hello"}}
{"type":"message_end","message":{"role":"assistant","provider":"p","model":"m","stopReason":"toolUse","content":[{"type":"thinking","thinking":"plan"},{"type":"text","text":"Hello"},{"type":"toolCall","id":"call-1","name":"read","arguments":{"path":"a"}}]}}
{"type":"tool_execution_start","toolCallId":"call-1","toolName":"read","args":{"path":"a"}}
{"type":"tool_execution_update","toolCallId":"call-1","toolName":"read","args":{"path":"a"},"partialResult":{"content":[]}}
{"type":"tool_execution_end","toolCallId":"call-1","toolName":"read","isError":false,"result":{"content":[{"type":"text","text":"done"}]}}
{"type":"message_start","message":{"role":"assistant","provider":"p","model":"m"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"Bye"}}
{"type":"message_end","message":{"role":"assistant","provider":"p","model":"m","stopReason":"stop","content":[{"type":"text","text":"Bye"}]}}
{"type":"agent_end","messages":[]}
{"type":"agent_settled","aborted":false}
EOF`,
	"claude": `/bin/cat >/dev/null
cat <<'EOF'
{"type":"system","subtype":"init","session_id":"s1","model":"m"}
{"type":"assistant","session_id":"s1","message":{"model":"m","content":[{"type":"thinking","thinking":"plan"},{"type":"text","text":"Hello"},{"type":"tool_use","id":"call-1","name":"read","input":{"path":"a"}}]}}
{"type":"user","session_id":"s1","message":{"content":[{"type":"tool_result","tool_use_id":"call-1","is_error":false,"content":[{"type":"text","text":"done"}]}]}}
{"type":"assistant","session_id":"s1","message":{"model":"m","content":[{"type":"text","text":"Bye"}]}}
{"type":"result","subtype":"success","is_error":false,"result":"Bye","session_id":"s1"}
EOF`,
	"codex": `/bin/cat >/dev/null
cat <<'EOF'
{"type":"thread.started","thread_id":"s1"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"r1","type":"reasoning","text":"plan"}}
{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"Hello"}}
{"type":"item.started","item":{"id":"call-1","type":"command_execution","command":"read a","status":"in_progress"}}
{"type":"item.completed","item":{"id":"call-1","type":"command_execution","command":"read a","aggregated_output":"done","exit_code":0,"status":"completed"}}
{"type":"item.completed","item":{"id":"m2","type":"agent_message","text":"Bye"}}
{"type":"turn.completed","usage":{"input_tokens":3,"cached_input_tokens":0,"output_tokens":2}}
EOF`,
	"grok": `cat <<'EOF'
{"type":"thinking","data":"plan"}
{"type":"text","data":"Hello"}
{"type":"tool_call","toolCallId":"call-1","toolName":"read","status":"pending","rawInput":{"path":"a"}}
{"type":"tool_call_update","toolCallId":"call-1","status":"in_progress"}
{"type":"tool_call_update","toolCallId":"call-1","status":"completed","content":[{"content":{"text":"done"}}],"rawOutput":{"exit_code":0}}
{"type":"text","data":"\n\nBye"}
{"type":"end","sessionId":"s1"}
EOF`,
	"praisonai": `/bin/cat >/dev/null
cat <<'EOF'
{"type":"session","session_id":"s1"}
{"type":"thinking","text":"plan"}
{"type":"text_delta","delta":"Hello"}
{"type":"assistant","text":"Hello"}
{"type":"tool_call","call_id":"call-1","name":"read","args":{"path":"a"}}
{"type":"tool_update","call_id":"call-1","name":"read","output":"reading"}
{"type":"tool_result","call_id":"call-1","name":"read","output":"done","is_error":false}
{"type":"text_delta","delta":"Bye"}
{"type":"assistant","text":"Bye"}
{"type":"usage","provider":"ollama","model":"qwen2.5-coder:7b","input_tokens":12,"output_tokens":5,"cache_read_tokens":2}
{"type":"end","session_id":"s1"}
EOF`,
	"opencode": `cat <<'EOF'
{"type":"step_start","sessionID":"s1"}
{"type":"reasoning","part":{"text":"plan"}}
{"type":"text","part":{"text":"Hello"}}
{"type":"tool_use","part":{"callID":"call-1","tool":"read","state":{"status":"completed","input":{"path":"a"},"output":"done"}}}
{"type":"text","part":{"text":"Bye"}}
EOF`,
	"gemini": `cat <<'EOF'
{"type":"init","session_id":"s1"}
{"type":"message","role":"user","content":"say hello"}
{"type":"message","role":"assistant","content":"Hel","delta":true}
{"type":"message","role":"assistant","content":"lo","delta":true}
{"type":"tool_use","tool_id":"call-1","tool_name":"read","parameters":{"path":"a"}}
{"type":"tool_result","tool_id":"call-1","status":"success","output":"done"}
{"type":"message","role":"assistant","content":"Bye","delta":true}
{"type":"result","status":"success"}
EOF`,
	"cursor_cli": `cat <<'EOF'
{"type":"system","subtype":"init","session_id":"s1"}
{"type":"user","message":{"content":[{"type":"text","text":"say hello"}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Hello"}]}}
{"type":"tool_call","subtype":"started","call_id":"call-1","tool_call":{"readToolCall":{"args":{"path":"a"}}}}
{"type":"tool_call","subtype":"completed","call_id":"call-1","tool_call":{"readToolCall":{"result":{"success":{"content":"done"}}}}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Bye"}]}}
{"type":"result","subtype":"success","result":"Bye"}
EOF`,
	"cline": `cat <<'EOF'
{"type":"say","say":"text","text":"Hel","partial":true}
{"type":"say","say":"text","text":"Hello"}
{"type":"say","say":"reasoning","text":"plan"}
{"type":"say","say":"completion_result","text":"Bye"}
EOF`,
	"qwen":    blockReply,
	"amp":     blockReply,
	"copilot": plainReply,
	"kiro":    plainReply,
	"antigravity": `cat <<'EOF'
{"event":"init","conversation_id":"s1","init":{"model":"m"}}
{"event":"step_update","step_update":{"conversation_id":"s1","step_index":1,"state":"ACTIVE","step_type":"agent_response","thinking_delta":"plan","text_delta":"Hel"}}
{"event":"step_update","step_update":{"conversation_id":"s1","step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"lo"}}
{"event":"step_update","step_update":{"conversation_id":"s1","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"read","tool_info":{"call_id":"call-1","name":"read","parameters":{"path":"a"}}}}
{"event":"step_update","step_update":{"conversation_id":"s1","step_index":2,"state":"DONE","step_type":"tool","tool_name":"read","tool_info":{"call_id":"call-1","name":"read","parameters":{"path":"a"},"output":"done"}}}
{"event":"step_update","step_update":{"conversation_id":"s1","step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"Bye"}}
{"event":"step_update","step_update":{"conversation_id":"s1","step_index":3,"state":"DONE","step_type":"agent_response"}}
{"event":"result","result":{"conversation_id":"s1","status":"SUCCESS","response":"Bye","usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}
EOF`,
	"omp": `/bin/cat >/dev/null
cat <<'EOF'
{"type":"session","id":"s1"}
{"type":"message_start","message":{"role":"assistant","provider":"p","model":"m"}}
{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"plan"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"Hello"}}
{"type":"message_end","message":{"role":"assistant","provider":"p","model":"m","stopReason":"toolUse","content":[{"type":"thinking","thinking":"plan"},{"type":"text","text":"Hello"},{"type":"toolCall","id":"call-1","name":"read","arguments":{"path":"a"}}]}}
{"type":"tool_execution_start","toolCallId":"call-1","toolName":"read","args":{"path":"a"}}
{"type":"tool_execution_update","toolCallId":"call-1","toolName":"read","args":{"path":"a"},"partialResult":{"content":[]}}
{"type":"tool_execution_end","toolCallId":"call-1","toolName":"read","isError":false,"result":{"content":[{"type":"text","text":"done"}]}}
{"type":"message_start","message":{"role":"assistant","provider":"p","model":"m"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"Bye"}}
{"type":"message_end","message":{"role":"assistant","provider":"p","model":"m","stopReason":"stop","content":[{"type":"text","text":"Bye"}]}}
{"type":"agent_end","messages":[]}
{"type":"agent_settled","aborted":false}
EOF`,
	"kimi":       acpReply,
	"traecli":    acpReply,
	"qoder":      acpReply,
	"qoderclicn": acpReply,
	"codebuddy":  acpReply,
	"codearts":   acpReply,
	"deveco":     acpReply,
	"zcode":      acpReply,
	"mcode":      acpReply,
	"dsh":        acpReply,
	"qwenpaw":    acpReply,
	"hermes":     acpReply,
	"reasonix":   acpReply,
	"dim":        acpReply,
	"muse":       acpReply,
	"openclaw":   blockThinkingReply,
	"zeroclaw":   blockThinkingReply,
	"devin":      blockThinkingReply,
	"droid": `cat <<'EOF'
{"type":"system","subtype":"init","session_id":"s1","model":"m"}
{"type":"thinking","text":"plan"}
{"type":"message","role":"assistant","text":"Hello","session_id":"s1"}
{"type":"tool_call","id":"call-1","toolName":"read","parameters":{"path":"a"}}
{"type":"tool_result","id":"call-1","toolName":"read","value":"done","isError":false}
{"type":"message","role":"assistant","text":"Bye","session_id":"s1"}
{"type":"completion","finalText":"Bye","session_id":"s1"}
EOF`,
}

const blockThinkingReply = `cat <<'EOF'
{"type":"system","session_id":"s1"}
{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"plan"},{"type":"text","text":"Hello"},{"type":"tool_use","id":"call-1","name":"read","input":{"path":"a"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call-1","content":"done"}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Bye"}]}}
{"type":"result","is_error":false,"result":"Bye"}
EOF`

const acpReply = `python3 -c '
import json, sys
def send(o):
    sys.stdout.write(json.dumps(o, separators=(",", ":")) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method", "")
    rid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": rid, "result": {"protocolVersion": 1, "agentCapabilities": {"loadSession": True}}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": rid, "result": {"sessionId": "s1"}})
    elif m in ("session/set_config_option", "session/set_model"):
        send({"jsonrpc": "2.0", "id": rid, "result": {}})
    elif m == "session/prompt":
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s1", "update": {"sessionUpdate": "agent_thought_chunk", "content": {"type": "text", "text": "plan"}}}})
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s1", "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "Hel"}}}})
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s1", "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "lo"}}}})
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s1", "update": {"sessionUpdate": "tool_call", "toolCallId": "call-1", "name": "read", "status": "in_progress", "rawInput": {"path": "a"}}}})
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s1", "update": {"sessionUpdate": "tool_call_update", "toolCallId": "call-1", "status": "completed", "content": [{"type": "content", "content": {"type": "text", "text": "done"}}]}}})
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s1", "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "Bye"}}}})
        send({"jsonrpc": "2.0", "id": rid, "result": {"stopReason": "end_turn", "usage": {"inputTokens": 3, "outputTokens": 2, "totalTokens": 5}}})
        break
'`

// Each fixture uses events available in the engine's requested headless mode.
const plainReply = "printf 'Hello\\n\\nBye\\n'"
const blockReply = `cat <<'EOF'
{"type":"system","session_id":"s1"}
{"type":"assistant","message":{"content":[{"type":"text","text":"Hello"},{"type":"tool_use","id":"call-1","name":"read","input":{"path":"a"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call-1","content":"done"}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Bye"}]}}
{"type":"result","is_error":false,"result":"Bye"}
EOF`

type toolStep struct {
	kind, callID string
	isError      bool
}

// summary is the engine-independent meaning of a run's events.
type summary struct {
	reply     string
	thinking  string
	tools     []toolStep
	toolDone  bool
	turnEnded bool
}

// canonical re-encodes a normalized event, so comparing it with the stored
// payload proves the adapter emitted exactly the canonical contract.
func canonical(t *testing.T, n protocol.NormalizedRunEvent) string {
	t.Helper()
	var value any
	switch {
	case n.Text != nil && n.Text.Type == protocol.TextDelta:
		value = protocol.Delta(n.Text.Delta)
	case n.Text != nil && n.Text.Type == protocol.TextBlock:
		value = protocol.Block(n.Text.Text)
	case n.Text != nil:
		value = protocol.TurnEndPayload{Type: protocol.TextTurnEnd, Texts: n.Text.Texts, Thinkings: n.Text.Thinkings,
			Unsupported: n.Text.Unsupported, Error: n.Text.Error}
	case n.Tool != nil:
		value = *n.Tool
	case n.Status != nil:
		value = *n.Status
	case n.Error != nil:
		value = *n.Error
	default:
		t.Fatalf("event %s is not canonical: %s", n.Kind, n.Raw)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestAdaptersEmitTheCanonicalRunEventContract(t *testing.T) {
	t.Parallel()
	full := summary{
		reply: "Hello\n\nBye", thinking: "plan", toolDone: true, turnEnded: true,
		tools: []toolStep{{kind: protocol.EventKindToolStart, callID: "call-1"}, {kind: protocol.EventKindToolEnd, callID: "call-1"}},
	}
	for _, engine := range agent.Engines() {
		t.Run(engine.Kind, func(t *testing.T) {
			want := full
			sessionID := "s1"
			switch engine.Kind {
			case agent.KindGemini, agent.KindCursor, agent.KindQwen, agent.KindAmp:
				want.thinking = ""
			case agent.KindCline:
				sessionID, want.tools, want.toolDone = "", nil, false
			case agent.KindCopilot, agent.KindKiro:
				sessionID, want.thinking, want.tools, want.toolDone = "", "", nil, false
			}
			body, ok := replyScripts[engine.Kind]
			if !ok {
				t.Fatalf("no conformance script for engine %q", engine.Kind)
			}
			binary := filepath.Join(t.TempDir(), engine.DefaultBinary)
			if err := os.WriteFile(binary, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			adapter, err := New(engine.Kind, Options{Binary: binary, LocalUserConfigDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			session, err := adapter.Start(t.Context(), agent.RunOptions{
				WorkDir: t.TempDir(), Prompt: "say hello", Mode: "json", Timeout: 10 * time.Second,
				EnvVars: map[string]string{"CONFORMANCE_SECRET": "never-leaks"},
			})
			if err != nil {
				t.Fatal(err)
			}
			var events []agent.Event
			drained := make(chan struct{})
			go func() {
				defer close(drained)
				for event := range session.Events() {
					events = append(events, event)
				}
			}()
			for range session.Usage() {
			}
			for range session.SessionID() {
			}
			<-drained
			result, err := session.Wait()
			if err != nil || result.Outcome != "completed" || result.FinalText == "" || result.SessionID != sessionID {
				t.Fatalf("result = %+v, %v", result, err)
			}

			var got summary
			items := make([]protocol.RunEventItem, len(events))
			var thinking strings.Builder
			for i, event := range events {
				items[i] = protocol.RunEventItem{Seq: int64(i + 1), Kind: event.Kind, Payload: event.Payload}
				n := protocol.NormalizeRunEvent(event.Kind, event.Payload)
				if n.Kind != event.Kind {
					t.Fatalf("event %d %s normalized to %q: %s", i, event.Kind, n.Kind, event.Payload)
				}
				if again := canonical(t, n); again != string(event.Payload) {
					t.Errorf("event %d %s is not byte-canonical:\n got %s\nwant %s", i, event.Kind, event.Payload, again)
				}
				switch {
				case event.Kind == protocol.EventKindThinking && n.Text.Type == protocol.TextDelta:
					thinking.WriteString(n.Text.Delta)
				case event.Kind == protocol.EventKindThinking:
					thinking.WriteString(n.Text.Text)
				case n.Tool != nil && event.Kind != protocol.EventKindToolUpdate:
					got.tools = append(got.tools, toolStep{kind: event.Kind, callID: n.Tool.CallID, isError: n.Tool.IsError})
					if event.Kind == protocol.EventKindToolEnd {
						got.toolDone = strings.Contains(string(n.Tool.Result), "done")
					}
				case n.Tool != nil:
					if !n.Tool.Partial || n.Tool.CallID != "call-1" {
						t.Errorf("tool update = %s", event.Payload)
					}
				case n.Status != nil:
					got.turnEnded = got.turnEnded || n.Status.Phase == protocol.StatusTurnEnd
				}
			}
			got.thinking = thinking.String()
			got.reply, _ = protocol.ReconstructAssistantText(items)
			if got.reply != want.reply || got.thinking != want.thinking || !slices.Equal(got.tools, want.tools) ||
				got.toolDone != want.toolDone || got.turnEnded != want.turnEnded {
				t.Fatalf("summary = %+v, want %+v", got, want)
			}
		})
	}
}

func TestResumeFailureBeforeOutputFallsBackToFreshAcrossAdapters(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"claude", "codex", "grok", "pi", "antigravity", "praisonai", "gemini"} {
		t.Run(kind, func(t *testing.T) {
			body := replyScripts[kind]
			binDir := t.TempDir()
			attemptsFile := filepath.Join(binDir, "attempts.txt")
			binary := filepath.Join(binDir, "fake-"+kind)
			script := `#!/bin/sh
printf '%s\n' "$*" >> "` + attemptsFile + `"
case " $* " in
  *" --resume "*|*" resume "*|*" --session-id "*|*" --session "*)
    printf 'session dead-session-id not found\n' >&2
    exit 1
    ;;
esac
` + body + "\n"
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			adapter, err := New(kind, Options{Binary: binary, LocalUserConfigDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			sessionDir := t.TempDir()
			freshCalled := false
			sess, err := adapter.Start(t.Context(), agent.RunOptions{
				WorkDir:     t.TempDir(),
				SessionDir:  sessionDir,
				SessionID:   "dead-session-id",
				Prompt:      "DELTA_PROMPT",
				FreshPrompt: func() string { freshCalled = true; return "FRESH_FULL_CONTEXT" },
				Mode:        "json",
				Timeout:     10 * time.Second,
			})
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			for range sess.Events() {
			}
			for range sess.Usage() {
			}
			var ids []string
			for id := range sess.SessionID() {
				ids = append(ids, id)
			}
			res, err := sess.Wait()
			if err != nil || res.Outcome != "completed" || !freshCalled {
				t.Fatalf("fallback failed: res=%+v err=%v freshCalled=%v", res, err, freshCalled)
			}
			if slices.Contains(ids, "dead-session-id") {
				t.Fatalf("unconfirmed dead-session-id emitted: %v", ids)
			}
		})
	}
}
