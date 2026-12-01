package openclaw

import (
	"encoding/json"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindOpenClaw, binary, streamcli.Command{
		Args:            []string{"agent", "--local", "--json"},
		PromptFlag:      "--message",
		PromptAfterArgs: true,
		Model:           true,
		Resume:          "--session-id",
		Aliases:         []string{"-m", "--system-prompt"},
		Decode:          decode,
	})
}

func decode(o *streamcli.Output, r streamcli.Record) {
	if sid := firstNonEmpty(r.String("session_id"), r.String("sessionId"), r.String("sessionID")); sid != "" {
		o.SessionID(sid)
	}
	if r["payloads"] != nil {
		meta := r.Object("meta").Object("agentMeta")
		o.SessionID(firstNonEmpty(meta.String("sessionId"), meta.String("session_id")))
		var payloads []streamcli.Record
		if json.Unmarshal(r["payloads"], &payloads) == nil {
			for _, p := range payloads {
				o.Text(p.String("text"))
			}
		}
		return
	}

	switch r.String("type") {
	case "thinking", "reasoning":
		o.Thinking(firstNonEmpty(r.String("text"), r.String("thinking")))
	case "text":
		o.Text(r.String("text"))
	case "tool_use":
		id := firstNonEmpty(r.String("call_id"), r.String("callId"), r.String("id"))
		name := firstNonEmpty(r.String("tool"), r.String("name"))
		o.ToolStart(id, name, r["input"])
	case "tool_result":
		id := firstNonEmpty(r.String("call_id"), r.String("callId"), r.String("id"))
		name := firstNonEmpty(r.String("tool"), r.String("name"))
		res := r["output"]
		if len(res) == 0 {
			res = r["text"]
		}
		o.ToolEnd(id, name, res, r.True("is_error") || r.True("isError"))
	case "lifecycle":
		phase := strings.ToLower(r.String("phase"))
		if phase == "error" || phase == "failed" {
			o.Fail(firstNonEmpty(r.String("error"), r.String("message")))
		} else if phase == "cancelled" || phase == "canceled" {
			o.Abort()
		}
	default:
		streamcli.MessageEvent(o, r)
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
