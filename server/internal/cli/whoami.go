package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func whoamiCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show your account and current workspace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			me, cfg, err := authenticatedProfile(cmd, deps)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s <%s>\nWorkspace: %s\n",
				tableText(me.User.Name), tableText(me.User.Email), tableText(workspaceName(me, cfg.WorkspaceID)))
			return err
		},
	}
}

func workspaceName(me profile, id string) string {
	for _, workspace := range me.Workspaces {
		if workspace.ID == id {
			return workspace.Name
		}
	}
	return "none selected"
}
