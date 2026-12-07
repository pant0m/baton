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

const projectFoldersPath = "/api/project-folders"

var projectFolderColumns = []string{"ID", "POSITION", "NAME"}

type projectFolderRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Position int32  `json:"position"`
}

func (row projectFolderRow) cells() []string {
	return []string{row.ID, strconv.Itoa(int(row.Position)), row.Name}
}

func projectFolderPath(id string) string {
	return projectFoldersPath + "/" + url.PathEscape(strings.TrimSpace(id))
}

func parseProjectFolderRef(raw string) (any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "none" {
		return nil, nil
	}
	id, err := uuid.Parse(trimmed)
	if err != nil || id == uuid.Nil {
		return nil, usageError("--folder must be a folder UUID or none")
	}
	return id.String(), nil
}

func projectProgressCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "progress <project-id>",
		Short: "Show weekly progress trend and completion forecast for a project",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, projectPath(args[0])+"/progress", nil, &raw); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			var trend struct {
				Points []struct {
					WeekStart string `json:"week_start"`
					Scope     int64  `json:"scope"`
					Completed int64  `json:"completed"`
				} `json:"points"`
				ForecastCompletionDate *string  `json:"forecast_completion_date"`
				WeeklyCompletionRate   *float64 `json:"weekly_completion_rate"`
			}
			if err := json.Unmarshal(raw, &trend); err != nil {
				return err
			}
			type progressRow struct {
				WeekStart string
				Scope     int64
				Completed int64
			}
			rows := make([]progressRow, 0, len(trend.Points))
			for _, pt := range trend.Points {
				rows = append(rows, progressRow{WeekStart: pt.WeekStart, Scope: pt.Scope, Completed: pt.Completed})
			}
			if err := printTable(cmd, []string{"WEEK_START", "SCOPE", "COMPLETED"}, rows, func(r progressRow) []string {
				return []string{r.WeekStart, strconv.FormatInt(r.Scope, 10), strconv.FormatInt(r.Completed, 10)}
			}); err != nil {
				return err
			}
			if trend.ForecastCompletionDate != nil {
				if trend.WeeklyCompletionRate != nil {
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "\nForecast completion: %s (%.2f/week)\n", *trend.ForecastCompletionDate, *trend.WeeklyCompletionRate)
				} else {
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "\nForecast completion: %s\n", *trend.ForecastCompletionDate)
				}
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "\nForecast completion: unavailable")
			return err
		},
	}
}

func projectFolderCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "folder", Short: "Manage project folders"}
	cmd.AddCommand(
		projectFolderListCommand(deps),
		projectFolderCreateCommand(deps),
		projectFolderUpdateCommand(deps),
		projectFolderDeleteCommand(deps),
		projectFolderMoveCommand(deps),
	)
	return cmd
}

func projectFolderListCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List workspace project folders",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Folders json.RawMessage `json:"folders"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, projectFoldersPath, nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.Folders, tablePrinter[projectFolderRow](cmd, projectFolderColumns))
		},
	}
}

func projectFolderCreateCommand(deps Deps) *cobra.Command {
	var (
		name     string
		position int
	)
	cmd := &cobra.Command{
		Use:   "create --name <name> [--position <n>]",
		Short: "Create a workspace project folder",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return usageError("--name is required")
			}
			payload := map[string]any{"name": name}
			if cmd.Flags().Changed("position") {
				if position < 0 {
					return usageError("--position must be a non-negative integer")
				}
				payload["position"] = position
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, projectFoldersPath, payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[projectFolderRow](cmd, projectFolderColumns))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Folder name (required)")
	cmd.Flags().IntVar(&position, "position", 0, "Optional non-negative sort position")
	return cmd
}

func projectFolderUpdateCommand(deps Deps) *cobra.Command {
	var (
		name     string
		position int
	)
	cmd := &cobra.Command{
		Use:     "update <folder-id> [--name <name>] [--position <n>]",
		Aliases: []string{"rename"},
		Short:   "Rename or reposition a workspace project folder",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("folder id must be a valid UUID")
			}
			payload := map[string]any{}
			if cmd.Flags().Changed("name") {
				if strings.TrimSpace(name) == "" {
					return usageError("--name cannot be empty")
				}
				payload["name"] = name
			}
			if cmd.Flags().Changed("position") {
				if position < 0 {
					return usageError("--position must be a non-negative integer")
				}
				payload["position"] = position
			}
			if len(payload) == 0 {
				return usageError("provide at least one field to update (--name or --position)")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, projectFolderPath(id.String()), payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[projectFolderRow](cmd, projectFolderColumns))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Updated folder name")
	cmd.Flags().IntVar(&position, "position", 0, "Updated sort position")
	return cmd
}

func projectFolderDeleteCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <folder-id>",
		Short: "Delete a project folder and move its projects back to no folder",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("folder id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			if err := client.Do(cmd.Context(), http.MethodDelete, projectFolderPath(id.String()), nil, nil); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				raw, _ := json.Marshal(map[string]any{"deleted": true, "folder_id": id.String()})
				return printJSON(cmd, client, raw)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Deleted folder %s\n", id.String())
			return err
		},
	}
}

func projectFolderMoveCommand(deps Deps) *cobra.Command {
	var (
		folderID string
		clear    bool
	)
	cmd := &cobra.Command{
		Use:   "move <project-id> (--folder <folder-id> | --none)",
		Short: "Move a project into a folder or remove it from its folder",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			hasFolder := strings.TrimSpace(folderID) != ""
			if hasFolder == clear {
				return usageError("specify exactly one of --folder or --none")
			}
			var target any
			if hasFolder {
				parsed, err := parseProjectFolderRef(folderID)
				if err != nil {
					return err
				}
				target = parsed
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, projectPath(args[0]), map[string]any{"folder_id": target}, &raw); err != nil {
				return err
			}
			return printProjectResource(cmd, client, raw, false)
		},
	}
	cmd.Flags().StringVar(&folderID, "folder", "", "Destination folder UUID")
	cmd.Flags().BoolVar(&clear, "none", false, "Remove project from its folder")
	return cmd
}
