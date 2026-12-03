package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const agentsPath = "/api/agents"

var agentColumns = []string{"ID", "NAME", "RUNTIME", "MODEL", "STATUS"}

type agentRow struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Description    string  `json:"description"`
	Instructions   string  `json:"instructions"`
	RuntimeID      *string `json:"runtime_id"`
	Model          string  `json:"model"`
	ThinkingLevel  string  `json:"thinking_level"`
	MaxConcurrency int     `json:"max_concurrency"`
	ArchivedAt     *string `json:"archived_at"`
	Visibility     string  `json:"visibility"`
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

func agentPath(id string) string {
	return agentsPath + "/" + url.PathEscape(id)
}

func agentCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: "Manage workspace agents"}
	addOutputFlag(cmd)
	cmd.AddCommand(
		agentListCommand(deps),
		agentGetCommand(deps),
		agentCreateCommand(deps),
		agentUpdateCommand(deps),
	)
	return cmd
}

func printAgentRows(cmd *cobra.Command, client *Client, rows []agentRow, showDetails bool) error {
	var machines map[string]string
	if slices.ContainsFunc(rows, func(row agentRow) bool {
		return row.RuntimeID != nil && *row.RuntimeID != ""
	}) {
		machines = client.loadRuntimeMachines(cmd.Context())
	}
	if err := printTable(cmd, agentColumns, rows, func(row agentRow) []string {
		return []string{row.ID, row.Name, row.runtimeLabel(machines), row.modelLabel(), row.status()}
	}); err != nil {
		return err
	}
	if showDetails && len(rows) > 0 {
		row := rows[0]
		if row.Visibility != "" {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nVisibility: %s\n", tableText(row.Visibility)); err != nil {
				return err
			}
		}
		if row.Description != "" {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nDescription: %s\n", tableText(row.Description)); err != nil {
				return err
			}
		}
		if row.Instructions != "" {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nInstructions: %s\n", tableText(row.Instructions)); err != nil {
				return err
			}
		}
	}
	return nil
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
				return printAgentRows(cmd, client, rows, false)
			})
		},
	}
	cmd.Flags().BoolVar(&includeArchived, "include-archived", false, "Include archived agents")
	return cmd
}

func agentGetCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Show an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, agentPath(args[0]), nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []agentRow) error {
				return printAgentRows(cmd, client, rows, true)
			})
		},
	}
}

func parseRuntimeIDFlag(value string) (any, error) {
	value = strings.TrimSpace(value)
	if value == "" || value == "none" {
		return nil, nil
	}
	id, err := uuid.Parse(value)
	if err != nil {
		return nil, usageError("--runtime must be a runtime UUID or none")
	}
	return id.String(), nil
}

func agentCreateCommand(deps Deps) *cobra.Command {
	var (
		name           string
		description    string
		runtimeID      string
		model          string
		thinkingLevel  string
		maxConcurrency int
		visibility     string
	)
	cmd := &cobra.Command{
		Use:   "create --name <name>",
		Short: "Create an agent",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			instructions, err := readTextSource(cmd, "instructions", args, false)
			if err != nil {
				return err
			}
			input := map[string]any{"name": name}
			if cmd.Flags().Changed("visibility") {
				if err := validateAgentVisibilityFlag(visibility); err != nil {
					return err
				}
				input["visibility"] = visibility
			}
			if cmd.Flags().Changed("description") {
				input["description"] = description
			}
			if instructions != nil {
				input["instructions"] = *instructions
			}
			if cmd.Flags().Changed("runtime") {
				rt, err := parseRuntimeIDFlag(runtimeID)
				if err != nil {
					return err
				}
				input["runtime_id"] = rt
			}
			if cmd.Flags().Changed("model") {
				input["model"] = model
			}
			if cmd.Flags().Changed("thinking-level") {
				input["thinking_level"] = thinkingLevel
			}
			if cmd.Flags().Changed("max-concurrency") {
				if maxConcurrency < 1 {
					return usageError("--max-concurrency must be at least 1")
				}
				input["max_concurrency"] = maxConcurrency
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, agentsPath, input, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []agentRow) error {
				return printAgentRows(cmd, client, rows, false)
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Agent name")
	_ = cmd.MarkFlagRequired("name")
	cmd.Flags().StringVar(&description, "description", "", "Agent description")
	cmd.Flags().String("instructions", "", "Agent system instructions")
	cmd.Flags().String("instructions-file", "", "Read agent system instructions from a file")
	cmd.Flags().StringVar(&runtimeID, "runtime", "", "Runtime UUID or none")
	cmd.Flags().StringVar(&model, "model", "", "Model identifier")
	cmd.Flags().StringVar(&thinkingLevel, "thinking-level", "", "Thinking level (off, minimal, low, medium, high, xhigh)")
	cmd.Flags().StringVar(&visibility, "visibility", "workspace", "Agent visibility (workspace or private)")
	cmd.Flags().IntVar(&maxConcurrency, "max-concurrency", 1, "Maximum concurrent runs for this agent")
	return cmd
}

func agentUpdateCommand(deps Deps) *cobra.Command {
	var (
		name           string
		description    string
		runtimeID      string
		model          string
		thinkingLevel  string
		maxConcurrency int
		visibility     string
	)
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			instructions, err := readTextSource(cmd, "instructions", nil, false)
			if err != nil {
				return err
			}
			input := map[string]any{}
			if cmd.Flags().Changed("visibility") {
				if err := validateAgentVisibilityFlag(visibility); err != nil {
					return err
				}
				input["visibility"] = visibility
			}
			if cmd.Flags().Changed("name") {
				input["name"] = name
			}
			if cmd.Flags().Changed("description") {
				input["description"] = description
			}
			if instructions != nil {
				input["instructions"] = *instructions
			}
			if cmd.Flags().Changed("runtime") {
				rt, err := parseRuntimeIDFlag(runtimeID)
				if err != nil {
					return err
				}
				input["runtime_id"] = rt
			}
			if cmd.Flags().Changed("model") {
				input["model"] = model
			}
			if cmd.Flags().Changed("thinking-level") {
				input["thinking_level"] = thinkingLevel
			}
			if cmd.Flags().Changed("max-concurrency") {
				if maxConcurrency < 1 {
					return usageError("--max-concurrency must be at least 1")
				}
				input["max_concurrency"] = maxConcurrency
			}
			if len(input) == 0 {
				return usageError("provide at least one field to update")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, agentPath(args[0]), input, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []agentRow) error {
				return printAgentRows(cmd, client, rows, false)
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Agent name")
	cmd.Flags().StringVar(&description, "description", "", "Agent description")
	cmd.Flags().String("instructions", "", "Agent system instructions")
	cmd.Flags().String("instructions-file", "", "Read agent system instructions from a file")
	cmd.Flags().StringVar(&runtimeID, "runtime", "", "Runtime UUID or none")
	cmd.Flags().StringVar(&model, "model", "", "Model identifier")
	cmd.Flags().StringVar(&thinkingLevel, "thinking-level", "", "Thinking level")
	cmd.Flags().StringVar(&visibility, "visibility", "", "Agent visibility (workspace or private)")
	cmd.Flags().IntVar(&maxConcurrency, "max-concurrency", 1, "Maximum concurrent runs for this agent")
	return cmd
}

func validateAgentVisibilityFlag(visibility string) error {
	if visibility != "workspace" && visibility != "private" {
		return usageError("--visibility must be workspace or private")
	}
	return nil
}
