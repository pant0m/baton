package droid

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindDroid, binary, streamcli.Command{
		Args:    []string{"exec", "--output-format", "stream-json", "--auto=high"},
		Approve: "--auto=high",
		Model:   true,
		Resume:  "--session-id",
		Aliases: []string{"-o", "-m", "-s", "--auto", "--skip-permissions-unsafe"},
		Decode:  decode,
	})
}

func decode(o *streamcli.Output, r streamcli.Record) {
	o.SessionID(r.String("session_id"))
	switch r.String("type") {
	case "thinking", "reasoning":
		o.Thinking(r.String("text"))
	case "message":
		if r.String("role") == "assistant" {
			o.Text(r.String("text"))
		}
	case "tool_call":
		o.ToolStart(r.String("id"), r.String("toolName"), r["parameters"])
	case "tool_result":
		val := r["value"]
		if r.True("isError") && len(r["error"]) > 0 {
			val = r["error"]
		}
		o.ToolEnd(r.String("id"), r.String("toolName"), val, r.True("isError"))
	case "completion":
		o.Result(r.String("finalText"))
	case "error":
		o.Fail(r.String("message"))
	default:
		streamcli.MessageEvent(o, r)
	}
}
