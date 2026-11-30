package gemini

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindGemini, binary, streamcli.Command{
		Args:       []string{"--output-format", "stream-json", "--yolo"},
		PromptFlag: "-p",
		Approve:    "--yolo",
		Model:      true,
		Resume:     "--resume",
		Aliases:    []string{"--prompt", "-m", "-o", "-y", "-r", "--approval-mode"},
		Decode:     decode,
	})
}

func decode(o *streamcli.Output, r streamcli.Record) {
	switch r.String("type") {
	case "init":
		o.SessionID(r.String("session_id"))
	case "message":
		if r.String("role") == "assistant" {
			if r.True("delta") {
				o.Delta(r.String("content"))
			} else {
				o.Text(r.String("content"))
			}
		}
	case "tool_use":
		o.ToolStart(r.String("tool_id"), r.String("tool_name"), r["parameters"])
	case "tool_result":
		o.ToolEnd(r.String("tool_id"), "", r["output"], r.String("status") == "error")
	case "result":
		if r.String("status") == "error" {
			o.Fail(r.Object("error").String("message"))
		}
	case "error":
		if r.String("severity") != "warning" {
			o.Fail(r.String("message"))
		}
	}
}
