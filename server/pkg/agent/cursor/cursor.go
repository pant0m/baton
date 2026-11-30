package cursor

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindCursor, binary, streamcli.Command{
		Args:     []string{"--print", "--output-format", "stream-json", "--force"},
		Approve:  "--force",
		Model:    true,
		Resume:   "--resume",
		Fallback: "agent",
		Aliases:  []string{"-p", "-f", "--stream-partial-output", "--continue"},
		Decode:   decode,
	})
}

func decode(o *streamcli.Output, r streamcli.Record) {
	streamcli.MessageEvent(o, r)
	if r.String("type") != "tool_call" {
		return
	}
	id := r.String("call_id")
	tools := r.Object("tool_call")
	for name := range tools {
		call := tools.Object(name)
		switch r.String("subtype") {
		case "started":
			o.ToolStart(id, name, call["args"])
		case "completed":
			o.ToolEnd(id, name, call["result"], call.Object("result")["error"] != nil)
		}
	}
}
