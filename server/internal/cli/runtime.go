package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"baton/server/pkg/protocol"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const runtimesPath = "/api/runtimes"

var runtimeColumns = []string{"ID", "MACHINE", "CLI", "STATUS", "VERSION", "SHARING"}

type runtimeRow struct {
	ID          string `json:"id"`
	MachineName string `json:"machine_name"`
	CLIKind     string `json:"cli_kind"`
	Online      bool   `json:"online"`
	CLIVersion  string `json:"cli_version"`
	SharingMode string `json:"sharing_mode"`
}

func (row runtimeRow) status() string {
	if row.Online {
		return "online"
	}
	return "offline"
}

func (row runtimeRow) cells() []string {
	return []string{row.ID, row.MachineName, row.CLIKind, row.status(), row.CLIVersion, row.SharingMode}
}

func (c *Client) loadRuntimeMachines(ctx context.Context) map[string]string {
	var result struct {
		Runtimes []struct {
			ID          string `json:"id"`
			MachineName string `json:"machine_name"`
		} `json:"runtimes"`
	}
	if err := c.Do(ctx, http.MethodGet, runtimesPath, nil, &result); err != nil {
		return nil
	}
	machines := make(map[string]string, len(result.Runtimes))
	for _, rt := range result.Runtimes {
		machines[rt.ID] = rt.MachineName
	}
	return machines
}

func runtimeCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "runtime", Short: "Inspect workspace runtimes and manage their machines"}
	addOutputFlag(cmd)
	cmd.AddCommand(runtimeListCommand(deps), runtimeModelsCommand(deps), runtimeRenameCommand(deps), runtimeShareCommand(deps))
	return cmd
}

func runtimePath(ref string) (string, error) {
	id, err := uuid.Parse(strings.TrimSpace(ref))
	if err != nil || id == uuid.Nil {
		return "", usageError("runtime ID must be a UUID")
	}
	return runtimesPath + "/" + id.String(), nil
}

func runtimeModelsPath(ref string) (string, error) {
	path, err := runtimePath(ref)
	if err != nil {
		return "", err
	}
	return path + "/models", nil
}

// writeRuntimeMachine sends a change to the runtime's machine and prints every runtime on it.
func writeRuntimeMachine(cmd *cobra.Command, deps Deps, method, path string, payload any) error {
	client, err := workspaceClient(cmd, deps)
	if err != nil {
		return err
	}
	var result struct {
		Runtimes json.RawMessage `json:"runtimes"`
	}
	if err := client.Do(cmd.Context(), method, path, payload, &result); err != nil {
		return err
	}
	return printCollection(cmd, client, result.Runtimes, tablePrinter[runtimeRow](cmd, runtimeColumns))
}

func runtimeRenameCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <runtime-id> <machine-name>",
		Short: "Rename the machine a runtime runs on, for all of its runtimes",
		Long: "Rename the machine a runtime runs on. The name applies to every runtime on that machine and is kept " +
			"when the daemon registers again. Only the runtime's owner or a workspace admin can rename it.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := runtimePath(args[0])
			if err != nil {
				return err
			}
			if strings.TrimSpace(args[1]) == "" {
				return usageError("machine name cannot be empty")
			}
			return writeRuntimeMachine(cmd, deps, http.MethodPatch, path, map[string]any{"machine_name": args[1]})
		},
	}
}

func runtimeShareCommand(deps Deps) *cobra.Command {
	var (
		mode    string
		members []string
	)
	cmd := &cobra.Command{
		Use:   "share <runtime-id> --mode private|members|workspace [--member <user-id>]...",
		Short: "Choose who can use the machine a runtime runs on",
		Long: "Choose who can bind agents to a machine and browse it: only its owner (private), the listed members " +
			"(members), or the whole workspace. Workspace owners and admins always can. The setting applies to every " +
			"runtime on the machine and replaces the previous member list; agents already bound stay bound.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := runtimePath(args[0])
			if err != nil {
				return err
			}
			switch mode {
			case "private", "members", "workspace":
			default:
				return usageError("--mode must be private, members, or workspace")
			}
			if mode != "members" && len(members) > 0 {
				return usageError("--member requires --mode members")
			}
			ids := make([]string, 0, len(members))
			for _, member := range members {
				id, err := uuid.Parse(strings.TrimSpace(member))
				if err != nil || id == uuid.Nil {
					return usageErrorf("--member %q must be a user UUID", member)
				}
				ids = append(ids, id.String())
			}
			payload := map[string]any{"sharing_mode": mode, "shared_user_ids": ids}
			return writeRuntimeMachine(cmd, deps, http.MethodPut, path+"/sharing", payload)
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "", "Who can use the machine: private, members, or workspace (required)")
	cmd.Flags().StringArrayVar(&members, "member", nil, "Workspace member user ID to share with; repeat for more (with --mode members)")
	return cmd
}

func runtimeModelsCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "models <runtime-id>",
		Short: "List runtime models and the default model when reported",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := runtimeModelsPath(args[0])
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []protocol.ListModelsResponse) error {
				models := rows[0]
				if models.DefaultModel != "" {
					if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Default model:", terminalText(client.redact(models.DefaultModel))); err != nil {
						return err
					}
				}
				if err := printTable(cmd, []string{"ID", "NAME"}, models.Models, func(model protocol.RuntimeModel) []string {
					return []string{model.ID, model.Name}
				}); err != nil || len(models.Unavailable) == 0 {
					return err
				}
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), "\nNot available on this machine:"); err != nil {
					return err
				}
				return printTable(cmd, []string{"ID", "NAME", "REASON"}, models.Unavailable, func(model protocol.UnavailableModel) []string {
					return []string{model.ID, model.Name, model.Reason}
				})
			})
		},
	}
}

func runtimeListCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List workspace runtimes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Runtimes json.RawMessage `json:"runtimes"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, runtimesPath, nil, &result); err != nil {
				return err
			}
			return printCollection(cmd, client, result.Runtimes, tablePrinter[runtimeRow](cmd, runtimeColumns))
		},
	}
}
