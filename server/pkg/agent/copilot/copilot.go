package copilot

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindCopilot, binary, streamcli.Command{
		Args:       []string{"--allow-all-tools"},
		PromptFlag: "-p",
		Approve:    "--allow-all-tools",
		Model:      true,
		Aliases:    []string{"--prompt", "--allow-all"},
	})
}
