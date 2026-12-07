package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const projectsPath = "/api/projects"

var (
	projectColumns         = []string{"ID", "STATUS", "NAME"}
	projectResourceColumns = []string{"ID", "KIND", "LABEL", "TARGET"}
)

type projectRow struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Status             string     `json:"status"`
	Priority           string     `json:"priority"`
	Icon               string     `json:"icon"`
	Description        string     `json:"description"`
	Lead               *apiPerson `json:"lead"`
	ArchivedAt         *string    `json:"archived_at,omitempty"`
	PausedAutopilotIDs []string   `json:"paused_autopilot_ids,omitempty"`
}

type projectSubscriptionRow struct {
	Subscribed      bool  `json:"subscribed"`
	SubscriberCount int64 `json:"subscriber_count"`
}

func (row projectRow) cells() []string { return []string{row.ID, row.Status, row.Name} }

type projectResourceRef struct {
	URL         string `json:"url"`
	GitRef      string `json:"git_ref"`
	MachineID   string `json:"machine_id"`
	Path        string `json:"path"`
	Mode        string `json:"mode"`
	DockerImage string `json:"docker_image"`
	AutoPR      bool   `json:"auto_pr"`
	BaseBranch  string `json:"base_branch"`
}

type projectResourceRow struct {
	ID        string             `json:"id"`
	ProjectID string             `json:"project_id"`
	Kind      string             `json:"kind"`
	Label     string             `json:"label"`
	Ref       projectResourceRef `json:"ref"`
}

func (row projectResourceRow) target() string {
	switch row.Kind {
	case "repository":
		target := row.Ref.URL
		if row.Ref.GitRef != "" {
			target += "@" + row.Ref.GitRef
		}
		return target
	case "local_directory":
		target := row.Ref.Path
		if row.Ref.Mode != "" {
			target += " (" + row.Ref.Mode + ")"
		}
		if row.Ref.MachineID != "" {
			target += " [" + row.Ref.MachineID + "]"
		}
		return target
	default:
		return ""
	}
}

func (row projectResourceRow) cells() []string {
	label := row.Label
	if label == "" {
		label = "-"
	}
	return []string{row.ID, row.Kind, label, row.target()}
}

func projectPath(id string) string {
	return projectsPath + "/" + url.PathEscape(id)
}

func projectCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "Manage projects"}
	addOutputFlag(cmd)
	cmd.AddCommand(
		projectListCommand(deps),
		projectGetCommand(deps),
		projectCreateCommand(deps),
		projectUpdateCommand(deps),
		projectArchiveCommand(deps),
		projectRestoreCommand(deps),
		projectSubscribeCommand(deps),
		projectUnsubscribeCommand(deps),
		projectProgressCommand(deps),
		projectActivitiesCommand(deps),
		projectFolderCommand(deps),
		projectResourceCommand(deps),
		projectWorkflowCommand(deps),
	)
	return cmd
}

func projectListCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List workspace projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Projects json.RawMessage `json:"projects"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, projectsPath, nil, &result); err != nil {
				return err
			}
			return printCollection(cmd, client, result.Projects, tablePrinter[projectRow](cmd, projectColumns))
		},
	}
}

func printProjectResource(cmd *cobra.Command, client *Client, payload json.RawMessage, showDescription bool) error {
	return printResource(cmd, client, payload, func(rows []projectRow) error {
		if err := printTable(cmd, projectColumns, rows, func(row projectRow) []string { return row.cells() }); err != nil {
			return err
		}
		if showDescription && rows[0].Description != "" {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "\nDescription: %s\n", tableText(rows[0].Description))
			return err
		}
		return nil
	})
}

func projectGetCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Show a project",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, projectPath(args[0]), nil, &raw); err != nil {
				return err
			}
			return printProjectResource(cmd, client, raw, true)
		},
	}
}

func parseLeadMember(value string) (any, error) {
	value = strings.TrimSpace(value)
	if value == "" || value == "none" {
		return nil, nil
	}
	value = strings.TrimPrefix(value, "member:")
	id, err := uuid.Parse(value)
	if err != nil {
		return nil, usageError("--lead-member must be a member UUID or none")
	}
	return map[string]string{"type": "member", "id": id.String()}, nil
}

func projectCreateCommand(deps Deps) *cobra.Command {
	var (
		name       string
		status     string
		priority   string
		icon       string
		leadMember string
		folder     string
	)
	cmd := &cobra.Command{
		Use:   "create --name <name>",
		Short: "Create a project",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			description, err := readTextSource(cmd, "description", args, false)
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			input := map[string]any{"name": name}
			if description != nil {
				input["description"] = *description
			}
			if cmd.Flags().Changed("status") {
				input["status"] = status
			}
			if cmd.Flags().Changed("priority") {
				input["priority"] = priority
			}
			if cmd.Flags().Changed("icon") {
				input["icon"] = icon
			}
			if cmd.Flags().Changed("lead-member") {
				lead, err := parseLeadMember(leadMember)
				if err != nil {
					return err
				}
				input["lead"] = lead
			}
			if cmd.Flags().Changed("folder") {
				folderRef, err := parseProjectFolderRef(folder)
				if err != nil {
					return err
				}
				input["folder_id"] = folderRef
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, projectsPath, input, &raw); err != nil {
				return err
			}
			return printProjectResource(cmd, client, raw, false)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Project name")
	_ = cmd.MarkFlagRequired("name")
	cmd.Flags().String("description", "", "Project description")
	cmd.Flags().String("description-file", "", "Read the project description from a file")
	cmd.Flags().StringVar(&status, "status", "", "Project status (planned, in_progress, paused, completed, or cancelled)")
	cmd.Flags().StringVar(&priority, "priority", "", "Project priority (none, low, medium, high, urgent)")
	cmd.Flags().StringVar(&icon, "icon", "", "Project icon")
	cmd.Flags().StringVar(&leadMember, "lead-member", "", "Project lead member UUID or none")
	cmd.Flags().StringVar(&folder, "folder", "", "Project folder UUID or none")
	return cmd
}

func projectUpdateCommand(deps Deps) *cobra.Command {
	var (
		name       string
		status     string
		priority   string
		icon       string
		leadMember string
		folder     string
	)
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a project",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			description, err := readTextSource(cmd, "description", nil, false)
			if err != nil {
				return err
			}
			input := map[string]any{}
			if cmd.Flags().Changed("name") {
				input["name"] = name
			}
			if description != nil {
				input["description"] = *description
			}
			if cmd.Flags().Changed("status") {
				input["status"] = status
			}
			if cmd.Flags().Changed("priority") {
				input["priority"] = priority
			}
			if cmd.Flags().Changed("icon") {
				input["icon"] = icon
			}
			if cmd.Flags().Changed("lead-member") {
				lead, err := parseLeadMember(leadMember)
				if err != nil {
					return err
				}
				input["lead"] = lead
			}
			if cmd.Flags().Changed("folder") {
				folderRef, err := parseProjectFolderRef(folder)
				if err != nil {
					return err
				}
				input["folder_id"] = folderRef
			}
			if len(input) == 0 {
				return emptyUpdateError("--name", "--description", "--description-file", "--status", "--priority", "--icon", "--lead-member", "--folder")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, projectPath(args[0]), input, &raw); err != nil {
				return err
			}
			return printProjectResource(cmd, client, raw, false)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Project name")
	cmd.Flags().String("description", "", "Project description")
	cmd.Flags().String("description-file", "", "Read the project description from a file")
	cmd.Flags().StringVar(&status, "status", "", "Project status (planned, in_progress, paused, completed, or cancelled)")
	cmd.Flags().StringVar(&priority, "priority", "", "Project priority")
	cmd.Flags().StringVar(&icon, "icon", "", "Project icon")
	cmd.Flags().StringVar(&leadMember, "lead-member", "", "Project lead member UUID or none")
	cmd.Flags().StringVar(&folder, "folder", "", "Project folder UUID or none")
	return cmd
}

func projectArchiveCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "archive <project-id>",
		Short: "Archive a project",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, projectPath(args[0])+"/archive", nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []projectRow) error {
				if err := printTable(cmd, projectColumns, rows, func(row projectRow) []string { return row.cells() }); err != nil {
					return err
				}
				if n := len(rows[0].PausedAutopilotIDs); n > 0 {
					noun := "autopilots"
					if n == 1 {
						noun = "autopilot"
					}
					_, err := fmt.Fprintf(cmd.OutOrStdout(), "\nPaused %d %s\n", n, noun)
					return err
				}
				return nil
			})
		},
	}
}

func projectRestoreCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "restore <project-id>",
		Short: "Restore an archived project",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, projectPath(args[0])+"/restore", nil, &raw); err != nil {
				return err
			}
			return printProjectResource(cmd, client, raw, false)
		},
	}
}

func projectSubscribeCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "subscribe <project-id>",
		Short: "Subscribe to project activity notifications",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProjectSubscription(cmd, deps, args[0], http.MethodPut, "Subscribed to")
		},
	}
}

func projectUnsubscribeCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "unsubscribe <project-id>",
		Short: "Unsubscribe from project activity notifications",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProjectSubscription(cmd, deps, args[0], http.MethodDelete, "Unsubscribed from")
		},
	}
}

func runProjectSubscription(cmd *cobra.Command, deps Deps, projectID, method, verb string) error {
	client, err := workspaceClient(cmd, deps)
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := client.Do(cmd.Context(), method, projectPath(projectID)+"/subscription", nil, &raw); err != nil {
		return err
	}
	if jsonOutput(cmd) {
		return printJSON(cmd, client, raw)
	}
	var sub projectSubscriptionRow
	if err := json.Unmarshal(raw, &sub); err != nil {
		return err
	}
	noun := "subscribers"
	if sub.SubscriberCount == 1 {
		noun = "subscriber"
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s project %s (%d %s)\n", verb, terminalText(projectID), sub.SubscriberCount, noun)
	return err
}

func projectResourceCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "resource", Short: "Manage project resources"}
	cmd.AddCommand(
		projectResourceListCommand(deps),
		projectResourceAddCommand(deps),
		projectResourceUpdateCommand(deps),
		projectResourceRemoveCommand(deps),
	)
	return cmd
}

func projectResourceListCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "list <project-id>",
		Short: "List resources attached to a project",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Resources json.RawMessage `json:"resources"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, projectPath(args[0])+"/resources", nil, &result); err != nil {
				return err
			}
			return printCollection(cmd, client, result.Resources, tablePrinter[projectResourceRow](cmd, projectResourceColumns))
		},
	}
}

func projectResourceAddCommand(deps Deps) *cobra.Command {
	var (
		kind        string
		label       string
		repoURL     string
		gitRef      string
		autoPR      bool
		baseBranch  string
		machineID   string
		localPath   string
		mode        string
		dockerImage string
	)
	cmd := &cobra.Command{
		Use:   "add <project-id> --kind <repository|local_directory>",
		Short: "Attach a repository or local directory to a project",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := map[string]any{}
			switch kind {
			case "repository":
				if strings.TrimSpace(repoURL) == "" {
					return usageError("--url is required when --kind is repository")
				}
				ref["url"] = repoURL
				if cmd.Flags().Changed("git-ref") {
					ref["git_ref"] = gitRef
				}
				if cmd.Flags().Changed("auto-pr") {
					ref["auto_pr"] = autoPR
				}
				if cmd.Flags().Changed("base-branch") {
					ref["base_branch"] = baseBranch
				}
			case "local_directory":
				if strings.TrimSpace(machineID) == "" {
					return usageError("--machine-id is required when --kind is local_directory")
				}
				if strings.TrimSpace(localPath) == "" {
					return usageError("--path is required when --kind is local_directory")
				}
				ref["machine_id"] = machineID
				ref["path"] = localPath
				if cmd.Flags().Changed("mode") {
					switch mode {
					case "in_place", "worktree", "docker_worktree":
					default:
						return usageError("--mode must be in_place, worktree, or docker_worktree")
					}
					ref["mode"] = mode
				}
				if cmd.Flags().Changed("docker-image") {
					ref["docker_image"] = dockerImage
				}
			default:
				return usageError("--kind must be repository or local_directory")
			}

			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			input := map[string]any{
				"kind": kind,
				"ref":  ref,
			}
			if cmd.Flags().Changed("label") {
				input["label"] = label
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, projectPath(args[0])+"/resources", input, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[projectResourceRow](cmd, projectResourceColumns))
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "Resource kind: repository or local_directory")
	_ = cmd.MarkFlagRequired("kind")
	cmd.Flags().StringVar(&label, "label", "", "Display label for the resource")
	cmd.Flags().StringVar(&repoURL, "url", "", "Git repository URL (for --kind repository)")
	cmd.Flags().StringVar(&gitRef, "git-ref", "", "Git branch, tag, or commit ref (for --kind repository)")
	cmd.Flags().BoolVar(&autoPR, "auto-pr", false, "Automatically open pull requests on completion (for --kind repository)")
	cmd.Flags().StringVar(&baseBranch, "base-branch", "", "Base branch for pull requests (for --kind repository)")
	cmd.Flags().StringVar(&machineID, "machine-id", "", "Daemon machine ID (for --kind local_directory)")
	cmd.Flags().StringVar(&localPath, "path", "", "Local directory path (for --kind local_directory)")
	cmd.Flags().StringVar(&mode, "mode", "", "Execution mode: in_place, worktree, or docker_worktree (for --kind local_directory)")
	cmd.Flags().StringVar(&dockerImage, "docker-image", "", "Docker image for docker_worktree mode")
	return cmd
}

func projectResourceUpdateCommand(deps Deps) *cobra.Command {
	var (
		label       string
		gitRef      string
		autoPR      bool
		baseBranch  string
		mode        string
		dockerImage string
		position    int
	)
	cmd := &cobra.Command{
		Use:   "update <project-id> <resource-id>",
		Short: "Update a project resource's label, position, or mutable ref settings",
		Args:  uuidArgs("project-id", "resource-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			input := map[string]any{}
			ref := map[string]any{}
			if cmd.Flags().Changed("label") {
				input["label"] = label
			}
			if cmd.Flags().Changed("position") {
				if position < 0 {
					return usageError("--position must be a non-negative integer")
				}
				input["position"] = position
			}
			if cmd.Flags().Changed("git-ref") {
				ref["git_ref"] = gitRef
			}
			if cmd.Flags().Changed("auto-pr") {
				ref["auto_pr"] = autoPR
			}
			if cmd.Flags().Changed("base-branch") {
				ref["base_branch"] = baseBranch
			}
			if cmd.Flags().Changed("mode") {
				switch mode {
				case "in_place", "worktree", "docker_worktree":
				default:
					return usageError("--mode must be in_place, worktree, or docker_worktree")
				}
				ref["mode"] = mode
			}
			if cmd.Flags().Changed("docker-image") {
				ref["docker_image"] = dockerImage
			}
			if len(ref) > 0 {
				input["ref"] = ref
			}
			if len(input) == 0 {
				return emptyUpdateError("--label", "--position", "--git-ref", "--auto-pr", "--base-branch", "--mode", "--docker-image")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, projectPath(args[0])+"/resources/"+url.PathEscape(args[1]), input, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[projectResourceRow](cmd, projectResourceColumns))
		},
	}
	cmd.Flags().StringVar(&label, "label", "", "Display label for the resource")
	cmd.Flags().IntVar(&position, "position", 0, "Non-negative display order position")
	cmd.Flags().StringVar(&gitRef, "git-ref", "", "Git branch, tag, or commit ref (repository only)")
	cmd.Flags().BoolVar(&autoPR, "auto-pr", false, "Automatically open pull requests (repository only)")
	cmd.Flags().StringVar(&baseBranch, "base-branch", "", "Base branch for pull requests (repository only)")
	cmd.Flags().StringVar(&mode, "mode", "", "Execution mode: in_place, worktree, or docker_worktree (local_directory only)")
	cmd.Flags().StringVar(&dockerImage, "docker-image", "", "Docker image for docker_worktree mode (local_directory only)")
	return cmd
}

func projectResourceRemoveCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <project-id> <resource-id>",
		Short: "Detach a resource from a project",
		Args:  uuidArgs("project-id", "resource-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			if err := client.Do(cmd.Context(), http.MethodDelete, projectPath(args[0])+"/resources/"+url.PathEscape(args[1]), nil, nil); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				raw, _ := json.Marshal(map[string]any{"removed": true, "project_id": args[0], "resource_id": args[1]})
				return printJSON(cmd, client, raw)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Removed resource %s\n", terminalText(args[1]))
			return err
		},
	}
}

type projectActivityRow struct {
	ID              string `json:"id"`
	IssueIdentifier string `json:"issue_identifier"`
	Action          string `json:"action"`
	CreatedAt       string `json:"created_at"`
	IssueTitle      string `json:"issue_title"`
}

func (r projectActivityRow) cells() []string {
	issue := r.IssueIdentifier
	if issue == "" {
		issue = "-"
	}
	return []string{issue, r.Action, r.CreatedAt, r.IssueTitle}
}

func projectActivitiesCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "activities <project-id>",
		Short: "List recent issue activities in a project",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Activities json.RawMessage `json:"activities"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, projectPath(args[0])+"/activities", nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.Activities, tablePrinter[projectActivityRow](cmd, []string{"ISSUE", "ACTION", "CREATED_AT", "TITLE"}))
		},
	}
}

func parseProjectWorkflowRef(raw string) (*string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "default" {
		return nil, nil
	}
	id, err := uuid.Parse(trimmed)
	if err != nil || id == uuid.Nil {
		return nil, usageError("--workflow must be a workflow UUID or default")
	}
	s := id.String()
	return &s, nil
}

func projectWorkflowCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "workflow", Short: "Preview and switch a project's workflow"}

	var previewWF string
	previewCmd := &cobra.Command{
		Use:   "preview <project-id>",
		Short: "Preview status remapping needed to switch a project's workflow",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			wfID, err := parseProjectWorkflowRef(previewWF)
			if err != nil {
				return err
			}
			path := projectPath(args[0]) + "/workflow-preview"
			if wfID != nil {
				path += "?workflow_id=" + url.QueryEscape(*wfID)
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &raw); err != nil {
				return err
			}
			return printJSON(cmd, client, raw)
		},
	}
	previewCmd.Flags().StringVar(&previewWF, "workflow", "", "Target workflow UUID (omit or 'default' for workspace default workflow)")

	var (
		setWF     string
		remapArgs []string
	)
	setCmd := &cobra.Command{
		Use:   "set <project-id>",
		Short: "Switch a project's workflow (with optional --remap from=to pairs)",
		Args:  uuidArgs("project-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			wfID, err := parseProjectWorkflowRef(setWF)
			if err != nil {
				return err
			}
			payload := map[string]any{"workflow_id": wfID}
			if len(remapArgs) > 0 {
				remap := make(map[string]string, len(remapArgs))
				for _, entry := range remapArgs {
					from, to, ok := strings.Cut(entry, "=")
					from, to = strings.TrimSpace(from), strings.TrimSpace(to)
					if !ok || from == "" || to == "" {
						return usageErrorf("--remap entries must be formatted as from_status=to_status (for example --remap in_review=in_progress), got %q", truncateRejected(entry))
					}
					remap[from] = to
				}
				payload["remap"] = remap
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPut, projectPath(args[0])+"/workflow", payload, &raw); err != nil {
				return err
			}
			return printProjectResource(cmd, client, raw, false)
		},
	}
	setCmd.Flags().StringVar(&setWF, "workflow", "", "Target workflow UUID (omit or 'default' for workspace default workflow)")
	setCmd.Flags().StringArrayVar(&remapArgs, "remap", nil, "Status remap pair as from_status=to_status (repeatable)")

	cmd.AddCommand(previewCmd, setCmd)
	return cmd
}
