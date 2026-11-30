package cline

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindCline, binary, streamcli.Command{
		Args:    []string{"-y", "--output-format", "stream-json"},
		Approve: "-y",
		Aliases: []string{"--yolo", "-F"},
		Decode:  decode,
	})
}

func decode(o *streamcli.Output, r streamcli.Record) {
	switch r.String("type") {
	case "say":
		if r.True("partial") {
			return
		}
		switch r.String("say") {
		case "text", "completion_result":
			o.Text(r.String("text"))
		case "reasoning":
			o.Thinking(r.String("text"))
		}
	case "run_result":
		if r.String("finishReason") == "aborted" {
			o.Abort()
		} else {
			o.Result(r.String("text"))
		}
	case "run_aborted":
		o.Abort()
	default:
		streamcli.MessageEvent(o, r)
	}
}
