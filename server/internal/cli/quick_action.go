package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const quickActionsPath = "/api/quick-actions"

var quickActionColumns = []string{"ID", "VISIBILITY", "USE_COUNT", "NAME"}

type quickActionRow struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Visibility string `json:"visibility"`
	UseCount   int32  `json:"use_count"`
}

func (row quickActionRow) cells() []string {
	vis := row.Visibility
	if vis == "" {
		vis = "workspace"
	}
	return []string{row.ID, vis, strconv.Itoa(int(row.UseCount)), row.Name}
}

func quickActionPath(id string) string {
	return quickActionsPath + "/" + url.PathEscape(strings.TrimSpace(id))
}

func validateQuickActionVisibilityFlag(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	switch v {
	case "workspace", "private":
		return v, nil
	default:
		return "", usageError("--visibility must be workspace or private")
	}
}

func parseOptionalTargetUUID(flagName, raw string, allowNone bool) (any, error) {
	trimmed := strings.TrimSpace(raw)
	if allowNone && (trimmed == "" || trimmed == "none") {
		return nil, nil
	}
	id, err := uuid.Parse(trimmed)
	if err != nil || id == uuid.Nil {
		if allowNone {
			return nil, usageError(flagName + " must be a valid UUID or none")
		}
		return nil, usageError(flagName + " must be a valid UUID")
	}
	return id.String(), nil
}

func quickActionCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "quick-action", Short: "Manage and run quick actions"}
	addOutputFlag(cmd)
	cmd.AddCommand(
		quickActionListCommand(deps),
		quickActionCreateCommand(deps),
		quickActionUpdateCommand(deps),
		quickActionDeleteCommand(deps),
		quickActionRunCommand(deps),
	)
	return cmd
}

func quickActionListCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List workspace and personal quick actions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				QuickActions json.RawMessage `json:"quick_actions"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, quickActionsPath, nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.QuickActions, tablePrinter[quickActionRow](cmd, quickActionColumns))
		},
	}
}

func quickActionCreateCommand(deps Deps) *cobra.Command {
	var (
		name       string
		desc       string
		prompt     string
		agentID    string
		squadID    string
		statusKey  string
		visibility string
	)
	cmd := &cobra.Command{
		Use:   "create --name <name> --prompt <prompt> [--visibility workspace|private]",
		Short: "Create a quick action",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return usageError("--name is required")
			}
			if strings.TrimSpace(prompt) == "" {
				return usageError("--prompt is required")
			}
			payload := map[string]any{
				"name":   name,
				"prompt": prompt,
			}
			if cmd.Flags().Changed("description") {
				payload["description"] = desc
			}
			if cmd.Flags().Changed("agent") {
				v, err := parseOptionalTargetUUID("--agent", agentID, false)
				if err != nil {
					return err
				}
				payload["target_agent_id"] = v
			}
			if cmd.Flags().Changed("squad") {
				v, err := parseOptionalTargetUUID("--squad", squadID, false)
				if err != nil {
					return err
				}
				payload["target_squad_id"] = v
			}
			if cmd.Flags().Changed("status") {
				payload["target_status_key"] = statusKey
			}
			if cmd.Flags().Changed("visibility") {
				v, err := validateQuickActionVisibilityFlag(visibility)
				if err != nil {
					return err
				}
				payload["visibility"] = v
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, quickActionsPath, payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[quickActionRow](cmd, quickActionColumns))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Quick action name (required)")
	cmd.Flags().StringVar(&desc, "description", "", "Short description")
	cmd.Flags().StringVar(&prompt, "prompt", "", "Instruction prompt (required)")
	cmd.Flags().StringVar(&agentID, "agent", "", "Target agent UUID")
	cmd.Flags().StringVar(&squadID, "squad", "", "Target squad UUID")
	cmd.Flags().StringVar(&statusKey, "status", "", "Target issue status key")
	cmd.Flags().StringVar(&visibility, "visibility", "", "Visibility: workspace or private")
	return cmd
}

func quickActionUpdateCommand(deps Deps) *cobra.Command {
	var (
		name       string
		desc       string
		prompt     string
		agentID    string
		squadID    string
		statusKey  string
		visibility string
	)
	cmd := &cobra.Command{
		Use:   "update <id> [--name ...] [--prompt ...] [--visibility workspace|private]",
		Short: "Update a quick action",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("quick action id must be a valid UUID")
			}
			payload := map[string]any{}
			if cmd.Flags().Changed("name") {
				payload["name"] = name
			}
			if cmd.Flags().Changed("description") {
				payload["description"] = desc
			}
			if cmd.Flags().Changed("prompt") {
				payload["prompt"] = prompt
			}
			if cmd.Flags().Changed("agent") {
				v, err := parseOptionalTargetUUID("--agent", agentID, true)
				if err != nil {
					return err
				}
				payload["target_agent_id"] = v
			}
			if cmd.Flags().Changed("squad") {
				v, err := parseOptionalTargetUUID("--squad", squadID, true)
				if err != nil {
					return err
				}
				payload["target_squad_id"] = v
			}
			if cmd.Flags().Changed("status") {
				payload["target_status_key"] = statusKey
			}
			if cmd.Flags().Changed("visibility") {
				v, err := validateQuickActionVisibilityFlag(visibility)
				if err != nil {
					return err
				}
				payload["visibility"] = v
			}
			if len(payload) == 0 {
				return emptyUpdateError("--name", "--description", "--prompt", "--agent", "--squad", "--status", "--visibility")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, quickActionPath(id.String()), payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[quickActionRow](cmd, quickActionColumns))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Quick action name")
	cmd.Flags().StringVar(&desc, "description", "", "Short description")
	cmd.Flags().StringVar(&prompt, "prompt", "", "Instruction prompt")
	cmd.Flags().StringVar(&agentID, "agent", "", "Target agent UUID or none")
	cmd.Flags().StringVar(&squadID, "squad", "", "Target squad UUID or none")
	cmd.Flags().StringVar(&statusKey, "status", "", "Target issue status key")
	cmd.Flags().StringVar(&visibility, "visibility", "", "Visibility: workspace or private")
	return cmd
}

func quickActionDeleteCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a quick action",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("quick action id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			if err := client.Do(cmd.Context(), http.MethodDelete, quickActionPath(id.String()), nil, nil); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				raw, _ := json.Marshal(map[string]any{"deleted": true, "id": id.String()})
				return printJSON(cmd, client, raw)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Deleted quick action %s\n", id.String())
			return err
		},
	}
}

func quickActionRunCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "run <quick-action-id> <issue>",
		Short: "Run a quick action on an issue",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			qaID, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || qaID == uuid.Nil {
				return usageError("quick action id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			path := "/api/issues/" + url.PathEscape(strings.TrimSpace(args[1])) + "/quick-actions/" + url.PathEscape(qaID.String()) + "/run"
			if err := client.Do(cmd.Context(), http.MethodPost, path, nil, &raw); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			var res struct {
				CommentID      string `json:"comment_id"`
				MovedStatusKey string `json:"moved_status_key"`
				RunQueued      *bool  `json:"run_queued"`
				RunID          string `json:"run_id"`
				TriggeredRunID string `json:"triggered_run_id"`
				TriggeredRuns  *[]struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"triggered_runs"`
				RunInputs *[]struct {
					RunID string `json:"run_id"`
					Kind  string `json:"kind"`
				} `json:"run_inputs"`
			}
			if err := json.Unmarshal(raw, &res); err != nil {
				return err
			}
			parts := []string{"comment " + terminalText(res.CommentID)}
			if res.MovedStatusKey != "" {
				parts = append(parts, "moved to "+terminalText(res.MovedStatusKey))
			}
			switch {
			case res.TriggeredRuns != nil && len(*res.TriggeredRuns) > 0:
				ids := make([]string, 0, len(*res.TriggeredRuns))
				triggeredSet := make(map[string]bool, len(*res.TriggeredRuns))
				for _, r := range *res.TriggeredRuns {
					ids = append(ids, terminalText(r.ID))
					triggeredSet[r.ID] = true
				}
				if len(ids) == 1 {
					parts = append(parts, "queued run "+ids[0])
				} else {
					parts = append(parts, "queued runs "+strings.Join(ids, ", "))
				}
				if res.RunInputs != nil {
					for _, in := range *res.RunInputs {
						if !triggeredSet[in.RunID] && in.Kind != "initial_comment" {
							parts = append(parts, formatQuickActionRunInput(in.Kind, in.RunID))
						}
					}
				}
			case res.TriggeredRunID != "":
				parts = append(parts, "queued run "+terminalText(res.TriggeredRunID))
			case res.RunID != "":
				parts = append(parts, "queued run "+terminalText(res.RunID))
			case res.RunInputs != nil && len(*res.RunInputs) > 0:
				parts = append(parts, "no run queued")
				for _, in := range *res.RunInputs {
					parts = append(parts, formatQuickActionRunInput(in.Kind, in.RunID))
				}
			case res.RunQueued != nil:
				if *res.RunQueued {
					parts = append(parts, "run queued")
				} else {
					parts = append(parts, "no run queued")
				}
			case res.TriggeredRuns != nil || res.RunInputs != nil:
				parts = append(parts, "no run queued")
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Ran quick action (%s)\n", strings.Join(parts, ", "))
			return err
		},
	}
}

func formatQuickActionRunInput(kind, runID string) string {
	cleanRunID := terminalText(runID)
	cleanKind := terminalText(kind)
	if cleanKind != "" {
		return "queued " + cleanKind + " input for run " + cleanRunID
	}
	return "queued input for run " + cleanRunID
}
