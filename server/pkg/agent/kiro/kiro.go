package kiro

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindKiro, binary, streamcli.Command{
		Args:    []string{"chat", "--no-interactive", "--trust-all-tools"},
		Approve: "--trust-all-tools",
		Model:   true,
		Aliases: []string{"-a", "--trust-tools"},
	})
}
