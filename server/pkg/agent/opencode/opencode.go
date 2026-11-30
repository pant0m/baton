package opencode

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindOpenCode, binary, streamcli.Command{
		Args:    []string{"run", "--format", "json"},
		Model:   true,
		Resume:  "--session",
		Aliases: []string{"-m", "-s", "--continue", "-c"},
		Decode:  decode,
	})
}

func decode(o *streamcli.Output, r streamcli.Record) {
	o.SessionID(r.String("sessionID"))
	part := r.Object("part")
	switch r.String("type") {
	case "text":
		o.Text(part.String("text"))
	case "reasoning":
		o.Thinking(part.String("text"))
	case "tool_use":
		id, name := part.String("callID"), part.String("tool")
		state := part.Object("state")
		o.ToolStart(id, name, state["input"])
		switch state.String("status") {
		case "completed":
			o.ToolEnd(id, name, state["output"], false)
		case "error":
			o.ToolEnd(id, name, state["error"], true)
		}
	case "error":
		o.Fail(r.Object("error").Object("data").String("message"))
	}
}
