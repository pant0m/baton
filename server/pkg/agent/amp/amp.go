package amp

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindAmp, binary, streamcli.Command{
		Args:       []string{"--stream-json", "--dangerously-allow-all"},
		PromptFlag: "-x",
		Approve:    "--dangerously-allow-all",
		Aliases:    []string{"--execute", "--stream-json-input"},
		Decode:     streamcli.MessageEvent,
	})
}
