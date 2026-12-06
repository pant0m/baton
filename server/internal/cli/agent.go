package cli

import (
	"context"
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
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	Description          string `json:"description"`
	Instructions         string `json:"instructions"`
	RuntimeID            *string `json:"runtime_id"`
	Model                string `json:"model"`
	ThinkingLevel         string   `json:"thinking_level"`
	MaxConcurrency        int      `json:"max_concurrency"`
	ArchivedAt            *string  `json:"archived_at"`
	SharedUserIDs         []string `json:"shared_user_ids"`
	Visibility            string   `json:"visibility"`
	ToolDetailsVisibility string   `json:"tool_details_visibility"`
	ConversationStarters  []struct {
		Label  string `json:"label"`
		Prompt string `json:"prompt"`
	} `json:"conversation_starters"`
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
		agentCopyCommand(deps),
		agentUpdateCommand(deps),
		agentArchiveCommand(deps),
		agentRestoreCommand(deps),
		agentSkillsCommand(deps),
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
		thinkingLevel         string
		maxConcurrency        int
		visibility            string
		toolDetailsVisibility string
		startersRaw           []string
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
			if err := agentAccessFlags(cmd, input, visibility); err != nil {
				return err
			}
			if cmd.Flags().Changed("tool-details-visibility") {
				if err := validateToolDetailsVisibilityFlag(toolDetailsVisibility); err != nil {
					return err
				}
				input["tool_details_visibility"] = toolDetailsVisibility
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
			if cmd.Flags().Changed("starter") {
				starters, err := parseConversationStarterFlags(startersRaw)
				if err != nil {
					return err
				}
				input["conversation_starters"] = starters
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
	cmd.Flags().StringVar(&thinkingLevel, "thinking-level", "", "Thinking level (off, minimal, low, medium, high, xhigh, or max)")
	cmd.Flags().StringVar(&visibility, "visibility", "workspace", "Agent visibility (workspace, members, or private)")
	cmd.Flags().StringSlice("shared-users", nil, "Comma-separated user UUIDs for members visibility")
	cmd.Flags().StringVar(&toolDetailsVisibility, "tool-details-visibility", "everyone", "Tool call details visibility (everyone or restricted)")
	cmd.Flags().IntVar(&maxConcurrency, "max-concurrency", 1, "Maximum concurrent runs for this agent")
	cmd.Flags().StringArrayVar(&startersRaw, "starter", nil, "Conversation starter as 'Label::Prompt' (repeatable, up to 6)")
	return cmd
}

func copyAgent(ctx context.Context, client *Client, sourceID string, overrides map[string]any, includeSkills bool) (json.RawMessage, error) {
	var src agentRow
	if err := client.Do(ctx, http.MethodGet, agentPath(sourceID), nil, &src); err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if src.Description != "" {
		payload["description"] = src.Description
	}
	if src.Instructions != "" {
		payload["instructions"] = src.Instructions
	}
	if src.RuntimeID != nil && *src.RuntimeID != "" {
		payload["runtime_id"] = *src.RuntimeID
	}
	if src.Model != "" {
		payload["model"] = src.Model
	}
	if src.ThinkingLevel != "" {
		payload["thinking_level"] = src.ThinkingLevel
	}
	if src.MaxConcurrency > 0 {
		payload["max_concurrency"] = src.MaxConcurrency
	}
	if src.Visibility != "" {
		payload["visibility"] = src.Visibility
	}
	if src.ToolDetailsVisibility != "" {
		payload["tool_details_visibility"] = src.ToolDetailsVisibility
	}
	if len(src.ConversationStarters) > 0 {
		payload["conversation_starters"] = src.ConversationStarters
	}
	for k, v := range overrides {
		payload[k] = v
	}
	if payload["visibility"] == "members" && overrides["shared_user_ids"] == nil && src.SharedUserIDs != nil {
		payload["shared_user_ids"] = src.SharedUserIDs
	}
	var createdRaw json.RawMessage
	if err := client.Do(ctx, http.MethodPost, agentsPath, payload, &createdRaw); err != nil {
		return nil, err
	}
	if includeSkills {
		var created struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(createdRaw, &created); err == nil && created.ID != "" {
			var srcSkills struct {
				Skills []struct {
					SkillID string `json:"skill_id"`
					Enabled bool   `json:"enabled"`
				} `json:"skills"`
			}
			if err := client.Do(ctx, http.MethodGet, agentPath(sourceID)+"/skills", nil, &srcSkills); err != nil {
				return nil, err
			}
			target := make(map[string]struct{}, len(srcSkills.Skills))
			for _, sk := range srcSkills.Skills {
				if sk.Enabled && sk.SkillID != "" {
					target[sk.SkillID] = struct{}{}
				}
			}
			if len(target) > 0 {
				if _, err := setAgentSkills(ctx, client, created.ID, target); err != nil {
					return nil, err
				}
			}
		}
	}
	return createdRaw, nil
}

func agentCopyCommand(deps Deps) *cobra.Command {
	var (
		name           string
		description    string
		runtimeID      string
		model          string
		thinkingLevel         string
		maxConcurrency        int
		visibility            string
		toolDetailsVisibility string
		copySkills            bool
	)
	cmd := &cobra.Command{
		Use:   "copy <source-id> --name <name>",
		Short: "Copy an existing agent's portable configuration (excluding env vars and custom args)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			instructions, err := readTextSource(cmd, "instructions", nil, false)
			if err != nil {
				return err
			}
			overrides := map[string]any{"name": name}
			if err := agentAccessFlags(cmd, overrides, visibility); err != nil {
				return err
			}
			if cmd.Flags().Changed("tool-details-visibility") {
				if err := validateToolDetailsVisibilityFlag(toolDetailsVisibility); err != nil {
					return err
				}
				overrides["tool_details_visibility"] = toolDetailsVisibility
			}
			if cmd.Flags().Changed("description") {
				overrides["description"] = description
			}
			if instructions != nil {
				overrides["instructions"] = *instructions
			}
			if cmd.Flags().Changed("runtime") {
				rt, err := parseRuntimeIDFlag(runtimeID)
				if err != nil {
					return err
				}
				overrides["runtime_id"] = rt
			}
			if cmd.Flags().Changed("model") {
				overrides["model"] = model
			}
			if cmd.Flags().Changed("thinking-level") {
				overrides["thinking_level"] = thinkingLevel
			}
			if cmd.Flags().Changed("max-concurrency") {
				if maxConcurrency < 1 {
					return usageError("--max-concurrency must be at least 1")
				}
				overrides["max_concurrency"] = maxConcurrency
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			raw, err := copyAgent(cmd.Context(), client, args[0], overrides, copySkills)
			if err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []agentRow) error {
				return printAgentRows(cmd, client, rows, false)
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "New agent name")
	_ = cmd.MarkFlagRequired("name")
	cmd.Flags().StringVar(&description, "description", "", "Override description")
	cmd.Flags().String("instructions", "", "Override system instructions")
	cmd.Flags().String("instructions-file", "", "Read override system instructions from a file")
	cmd.Flags().StringVar(&runtimeID, "runtime", "", "Override runtime UUID or none")
	cmd.Flags().StringVar(&model, "model", "", "Override model identifier")
	cmd.Flags().StringVar(&thinkingLevel, "thinking-level", "", "Override thinking level")
	cmd.Flags().StringVar(&visibility, "visibility", "", "Override visibility (workspace, members, or private)")
	cmd.Flags().StringSlice("shared-users", nil, "Comma-separated user UUIDs for members visibility")
	cmd.Flags().StringVar(&toolDetailsVisibility, "tool-details-visibility", "", "Override tool call details visibility (everyone or restricted)")
	cmd.Flags().IntVar(&maxConcurrency, "max-concurrency", 1, "Override maximum concurrent runs")
	cmd.Flags().BoolVar(&copySkills, "copy-skills", true, "Copy enabled skill bindings from the source agent")
	return cmd
}

func agentUpdateCommand(deps Deps) *cobra.Command {
	var (
		name           string
		description    string
		runtimeID      string
		model          string
		thinkingLevel         string
		maxConcurrency        int
		visibility            string
		toolDetailsVisibility string
		startersRaw           []string
		clearStarters         bool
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
			if err := agentAccessFlags(cmd, input, visibility); err != nil {
				return err
			}
			if cmd.Flags().Changed("tool-details-visibility") {
				if err := validateToolDetailsVisibilityFlag(toolDetailsVisibility); err != nil {
					return err
				}
				input["tool_details_visibility"] = toolDetailsVisibility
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
			if clearStarters {
				if cmd.Flags().Changed("starter") {
					return usageError("cannot combine --clear-starters with --starter")
				}
				input["conversation_starters"] = []map[string]string{}
			} else if cmd.Flags().Changed("starter") {
				starters, err := parseConversationStarterFlags(startersRaw)
				if err != nil {
					return err
				}
				input["conversation_starters"] = starters
			}
			if len(input) == 0 {
				return emptyUpdateError(
					"--name", "--description", "--instructions", "--instructions-file", "--runtime",
					"--model", "--thinking-level", "--max-concurrency", "--visibility", "--shared-users",
					"--tool-details-visibility", "--starter", "--clear-starters",
				)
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
	cmd.Flags().StringVar(&thinkingLevel, "thinking-level", "", "Thinking level (off, minimal, low, medium, high, xhigh, max, or empty to reset)")
	cmd.Flags().StringVar(&visibility, "visibility", "", "Agent visibility (workspace, members, or private)")
	cmd.Flags().StringSlice("shared-users", nil, "Comma-separated user UUIDs for members visibility")
	cmd.Flags().StringVar(&toolDetailsVisibility, "tool-details-visibility", "", "Tool call details visibility (everyone or restricted)")
	cmd.Flags().IntVar(&maxConcurrency, "max-concurrency", 1, "Maximum concurrent runs for this agent")
	cmd.Flags().StringArrayVar(&startersRaw, "starter", nil, "Conversation starter as 'Label::Prompt' (repeatable, up to 6)")
	cmd.Flags().BoolVar(&clearStarters, "clear-starters", false, "Clear custom conversation starters")
	return cmd
}

func parseConversationStarterFlags(raw []string) ([]map[string]string, error) {
	out := make([]map[string]string, 0, len(raw))
	for _, entry := range raw {
		label, prompt, ok := strings.Cut(entry, "::")
		label = strings.TrimSpace(label)
		prompt = strings.TrimSpace(prompt)
		if !ok || label == "" || prompt == "" {
			return nil, usageError("--starter must be formatted as 'Label::Prompt' with non-empty label and prompt")
		}
		out = append(out, map[string]string{"label": label, "prompt": prompt})
	}
	return out, nil
}

func agentAccessFlags(cmd *cobra.Command, input map[string]any, visibility string) error {
	if cmd.Flags().Changed("visibility") {
		if err := validateAgentVisibilityFlag(visibility); err != nil {
			return err
		}
		input["visibility"] = visibility
	}
	if cmd.Flags().Changed("shared-users") {
		users, err := cmd.Flags().GetStringSlice("shared-users")
		if err != nil {
			return err
		}
		for i, user := range users {
			id, err := uuid.Parse(strings.TrimSpace(user))
			if err != nil || id == uuid.Nil {
				return usageError("--shared-users must contain user UUIDs")
			}
			users[i] = id.String()
		}
		input["shared_user_ids"] = users
	}
	return nil
}

func validateAgentVisibilityFlag(visibility string) error {
	if visibility != "workspace" && visibility != "members" && visibility != "private" {
		return usageError("--visibility must be workspace, members, or private")
	}
	return nil
}

func validateToolDetailsVisibilityFlag(visibility string) error {
	if visibility != "everyone" && visibility != "restricted" {
		return usageError("--tool-details-visibility must be everyone or restricted")
	}
	return nil
}

func agentArchiveCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "archive <id>",
		Short: "Archive an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, agentPath(args[0])+"/archive", nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []agentRow) error {
				return printAgentRows(cmd, client, rows, false)
			})
		},
	}
}

func agentRestoreCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "restore <id>",
		Short: "Restore an archived agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, agentPath(args[0])+"/restore", nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []agentRow) error {
				return printAgentRows(cmd, client, rows, false)
			})
		},
	}
}

func agentSkillsCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "skills", Short: "Manage skills bound to an agent"}
	listCmd := &cobra.Command{
		Use:   "list <agent-id>",
		Short: "List skills bound to an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Skills json.RawMessage `json:"skills"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, agentPath(args[0])+"/skills", nil, &res); err != nil {
				return err
			}
			type row struct {
				SkillID     string `json:"skill_id"`
				Name        string `json:"name"`
				Enabled     bool   `json:"enabled"`
				Description string `json:"description"`
			}
			return printCollection(cmd, client, res.Skills, func(rows []row) error {
				return printTable(cmd, []string{"SKILL_ID", "NAME", "ENABLED", "DESCRIPTION"}, rows, func(r row) []string {
					return []string{r.SkillID, r.Name, fmt.Sprintf("%t", r.Enabled), r.Description}
				})
			})
		},
	}
	addCmd := &cobra.Command{
		Use:   "add <agent-id> <skill-id>",
		Short: "Bind a skill to an agent",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := uuid.Parse(args[1]); err != nil {
				return usageError("skill-id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPut, agentPath(args[0])+"/skills/"+url.PathEscape(args[1]), map[string]any{"enabled": true}, &raw); err != nil {
				return err
			}
			return printJSON(cmd, client, raw)
		},
	}
	var skillIDs []string
	setCmd := &cobra.Command{
		Use:   "set <agent-id>",
		Short: "Replace the exact set of skills bound to an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := make(map[string]struct{}, len(skillIDs))
			for _, rawID := range skillIDs {
				id, err := uuid.Parse(strings.TrimSpace(rawID))
				if err != nil || id == uuid.Nil {
					return usageError("--skill must be a valid UUID")
				}
				target[id.String()] = struct{}{}
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			out, err := setAgentSkills(cmd.Context(), client, args[0], target)
			if err != nil {
				return err
			}
			return printJSON(cmd, client, out)
		},
	}
	setCmd.Flags().StringArrayVar(&skillIDs, "skill", nil, "Skill UUID to keep bound (repeatable; omit all to unbind all)")
	cmd.AddCommand(listCmd, addCmd, setCmd)
	return cmd
}

func setAgentSkills(ctx context.Context, client *Client, agentID string, target map[string]struct{}) (json.RawMessage, error) {
	var current struct {
		Skills []struct {
			SkillID string `json:"skill_id"`
		} `json:"skills"`
	}
	if err := client.Do(ctx, http.MethodGet, agentPath(agentID)+"/skills", nil, &current); err != nil {
		return nil, err
	}
	existing := make(map[string]struct{}, len(current.Skills))
	for _, s := range current.Skills {
		existing[s.SkillID] = struct{}{}
		if _, keep := target[s.SkillID]; !keep {
			if err := client.Do(ctx, http.MethodDelete, agentPath(agentID)+"/skills/"+url.PathEscape(s.SkillID), nil, nil); err != nil {
				return nil, err
			}
		}
	}
	for id := range target {
		if err := client.Do(ctx, http.MethodPut, agentPath(agentID)+"/skills/"+url.PathEscape(id), map[string]any{"enabled": true}, nil); err != nil {
			return nil, err
		}
	}
	var updated json.RawMessage
	if err := client.Do(ctx, http.MethodGet, agentPath(agentID)+"/skills", nil, &updated); err != nil {
		return nil, err
	}
	return updated, nil
}
