package zeroclaw

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindZeroClaw, binary, streamcli.Command{
		Args:    []string{"run", "--output-format", "stream-json"},
		Model:   true,
		Resume:  "--session",
		Aliases: []string{"-p", "--print", "-m", "-s", "--session-id", "--resume"},
		Decode:  streamcli.MessageEvent,
	})
}
