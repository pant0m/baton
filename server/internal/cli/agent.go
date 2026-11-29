package cli

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/spf13/cobra"
)

const agentsPath = "/api/agents"

var agentColumns = []string{"ID", "NAME", "RUNTIME", "MODEL", "STATUS"}

type agentRow struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	RuntimeID  *string `json:"runtime_id"`
	Model      string  `json:"model"`
	ArchivedAt *string `json:"archived_at"`
}

func (row agentRow) status() string {
	if row.ArchivedAt != nil && *row.ArchivedAt != "" {
		return "archived"
	}
	return "active"
}

func (row agentRow) modelLabel() string {
	if row.Model == "" {
		return "default"
	}
	return row.Model
}

func (row agentRow) runtimeLabel(machines map[string]string) string {
	if row.RuntimeID == nil || *row.RuntimeID == "" {
		return "none"
	}
	if name := machines[*row.RuntimeID]; name != "" {
		return name
	}
	return *row.RuntimeID
}

func agentCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: "Inspect workspace agents"}
	addOutputFlag(cmd)
	cmd.AddCommand(agentListCommand(deps))
	return cmd
}

func agentListCommand(deps Deps) *cobra.Command {
	var includeArchived bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workspace agents",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			path := agentsPath
			if includeArchived {
				path += "?include_archived=true"
			}
			var result struct {
				Agents json.RawMessage `json:"agents"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &result); err != nil {
				return err
			}
			return printCollection(cmd, client, result.Agents, func(rows []agentRow) error {
				var machines map[string]string
				if slices.ContainsFunc(rows, func(row agentRow) bool {
					return row.RuntimeID != nil && *row.RuntimeID != ""
				}) {
					machines = client.loadRuntimeMachines(cmd.Context())
				}
				return printTable(cmd, agentColumns, rows, func(row agentRow) []string {
					return []string{row.ID, row.Name, row.runtimeLabel(machines), row.modelLabel(), row.status()}
				})
			})
		},
	}
	cmd.Flags().BoolVar(&includeArchived, "include-archived", false, "Include archived agents")
	return cmd
}
