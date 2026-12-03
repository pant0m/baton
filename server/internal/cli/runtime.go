package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"baton/server/pkg/protocol"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const runtimesPath = "/api/runtimes"

var runtimeColumns = []string{"ID", "MACHINE", "CLI", "STATUS", "VERSION"}

type runtimeRow struct {
	ID          string `json:"id"`
	MachineName string `json:"machine_name"`
	CLIKind     string `json:"cli_kind"`
	Online      bool   `json:"online"`
	CLIVersion  string `json:"cli_version"`
}

func (row runtimeRow) status() string {
	if row.Online {
		return "online"
	}
	return "offline"
}

func (row runtimeRow) cells() []string {
	return []string{row.ID, row.MachineName, row.CLIKind, row.status(), row.CLIVersion}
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
	cmd := &cobra.Command{Use: "runtime", Short: "Inspect workspace runtimes"}
	addOutputFlag(cmd)
	cmd.AddCommand(runtimeListCommand(deps), runtimeModelsCommand(deps))
	return cmd
}

func runtimeModelsPath(ref string) (string, error) {
	id, err := uuid.Parse(ref)
	if err != nil || id == uuid.Nil {
		return "", usageError("runtime ID must be a UUID")
	}
	return runtimesPath + "/" + id.String() + "/models", nil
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
				return printTable(cmd, []string{"ID", "NAME"}, models.Models, func(model protocol.RuntimeModel) []string {
					return []string{model.ID, model.Name}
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
