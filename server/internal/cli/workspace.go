package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func workspaceCommand(deps Deps) *cobra.Command {
	command := &cobra.Command{Use: "workspace", Short: "Manage your workspace selection"}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List your workspaces",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			me, cfg, err := authenticatedProfile(cmd, deps)
			if err != nil {
				return err
			}
			for _, workspace := range me.Workspaces {
				marker := " "
				if workspace.ID == cfg.WorkspaceID {
					marker = "*"
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s\t%s\n", marker, tableText(workspace.Slug), tableText(workspace.Name)); err != nil {
					return err
				}
			}
			return nil
		},
	}, &cobra.Command{
		Use:   "use <slug>",
		Short: "Select a workspace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			me, cfg, err := authenticatedProfile(cmd, deps)
			if err != nil {
				return err
			}
			slugs := make([]string, 0, len(me.Workspaces))
			for _, workspace := range me.Workspaces {
				if workspace.Slug == args[0] {
					latest, err := loadConfig()
					if err != nil {
						return err
					}
					if latest.ServerURL != cfg.ServerURL || latest.Token != cfg.Token {
						return errors.New("login configuration changed. Retry workspace selection")
					}
					latest.WorkspaceID = workspace.ID
					if err := saveConfig(latest); err != nil {
						return err
					}
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "Selected workspace %s\n", tableText(workspace.Name))
					return err
				}
				slugs = append(slugs, terminalText(workspace.Slug))
			}
			if len(slugs) == 0 {
				return notFoundErrorf("no workspaces available")
			}
			return notFoundErrorf("unknown workspace. Available slugs: %s", redactTokens(strings.Join(slugs, ", ")))
		},
	})
	return command
}
