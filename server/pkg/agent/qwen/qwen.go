package qwen

import (
	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/streamcli"
)

func New(binary string) agent.Adapter {
	return streamcli.New(agent.KindQwen, binary, streamcli.Command{
		Args:       []string{"--output-format", "stream-json", "--yolo"},
		PromptFlag: "-p",
		Approve:    "--yolo",
		Model:      true,
		Resume:     "--resume",
		Aliases:    []string{"--prompt", "-m", "-o", "-y", "-r", "--approval-mode", "--include-partial-messages", "--input-format", "--continue"},
		Decode:     streamcli.MessageEvent,
	})
}
