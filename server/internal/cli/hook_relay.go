package cli

import (
	"github.com/spf13/cobra"

	"baton/server/pkg/agent"
)

func hookRelayCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "hook-relay",
		Short:  "Forward runtime lifecycle hook events to the local relay",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return agent.ForwardHookRelayFromEnv(cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
}
