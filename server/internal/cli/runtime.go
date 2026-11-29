package cli

import (
	"context"
	"encoding/json"
	"net/http"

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
	cmd.AddCommand(runtimeListCommand(deps))
	return cmd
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
