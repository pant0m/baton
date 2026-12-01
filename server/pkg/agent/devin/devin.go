package devin

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindDevin, binary, streamcli.Command{
		Args:    []string{"--print", "--output-format", "stream-json", "--auto-approve"},
		Approve: "--auto-approve",
		Model:   true,
		Resume:  "--resume",
		Aliases: []string{"-p", "-m", "-r", "--session-id"},
		Decode:  streamcli.MessageEvent,
	})
}
