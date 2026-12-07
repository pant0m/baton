package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

var runColumns = []string{"ID", "STATUS", "TRIGGER", "AGENT_ID", "CREATED_AT"}
var runDescendantColumns = []string{"ISSUE", "ID", "STATUS", "TRIGGER", "AGENT_ID", "CREATED_AT"}
var runShowColumns = []string{"ID", "STATUS", "TRIGGER", "AGENT_ID", "EVIDENCE", "CREATED_AT"}

type runRow struct {
	ID              string    `json:"id"`
	Status          string    `json:"status"`
	TriggerKind     string    `json:"trigger_kind"`
	AgentID         string    `json:"agent_id"`
	IssueIdentifier string    `json:"issue_identifier"`
	CreatedAt       time.Time `json:"created_at"`
	Evidence        string    `json:"evidence"`
	EvidenceChecks  int       `json:"evidence_checks"`
}

func (r runRow) evidenceCell() string {
	switch {
	case r.Evidence == "":
		return "-"
	case r.Evidence == "checked":
		return fmt.Sprintf("checked (%d)", r.EvidenceChecks)
	default:
		return r.Evidence
	}
}

func (r runRow) cells() []string {
	return []string{r.ID, r.Status, r.TriggerKind, r.AgentID, r.CreatedAt.UTC().Format(time.RFC3339)}
}

func (r runRow) cellsWithIssue() []string {
	return []string{r.IssueIdentifier, r.ID, r.Status, r.TriggerKind, r.AgentID, r.CreatedAt.UTC().Format(time.RFC3339)}
}

func runCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "run", Short: "Inspect, cancel, or rerun agent runs"}
	addOutputFlag(cmd)
	cancelCmd := &cobra.Command{
		Use:   "cancel <run-id>",
		Short: "Cancel a queued or active issue run",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := uuid.Parse(args[0]); err != nil {
				return usageError("run-id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, "/api/runs/"+url.PathEscape(args[0])+"/cancel", nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []runRow) error {
				return printTable(cmd, runColumns, rows, func(r runRow) []string { return r.cells() })
			})
		},
	}
	rerunCmd := &cobra.Command{
		Use:   "rerun <run-id>",
		Short: "Retry a failed or cancelled issue run",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := uuid.Parse(args[0]); err != nil {
				return usageError("run-id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, "/api/runs/"+url.PathEscape(args[0])+"/retry", nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []runRow) error {
				return printTable(cmd, runColumns, rows, func(r runRow) []string { return r.cells() })
			})
		},
	}
	showCmd := &cobra.Command{
		Use:   "show <run-id>",
		Short: "Show an issue run, including the evidence its completion rests on",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := uuid.Parse(args[0]); err != nil {
				return usageError("run-id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/runs/"+url.PathEscape(args[0]), nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []runRow) error {
				return printTable(cmd, runShowColumns, rows, func(r runRow) []string {
					return []string{r.ID, r.Status, r.TriggerKind, r.AgentID, r.evidenceCell(), r.CreatedAt.UTC().Format(time.RFC3339)}
				})
			})
		},
	}
	cmd.AddCommand(cancelCmd, rerunCmd, showCmd)
	return cmd
}

// --- Labels ---

type labelRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

func labelCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "label", Short: "Manage workspace labels"}
	addOutputFlag(cmd)
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List workspace labels",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Labels json.RawMessage `json:"labels"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/labels", nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.Labels, func(rows []labelRow) error {
				return printTable(cmd, []string{"ID", "NAME", "COLOR", "DESCRIPTION"}, rows, func(r labelRow) []string {
					return []string{r.ID, r.Name, r.Color, r.Description}
				})
			})
		},
	}
	var createName, createColor, createDesc string
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workspace label",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(createName) == "" {
				return usageError("--name is required")
			}
			payload := map[string]any{"name": createName}
			if cmd.Flags().Changed("color") {
				payload["color"] = createColor
			}
			if cmd.Flags().Changed("description") {
				payload["description"] = createDesc
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, "/api/labels", payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []labelRow) error {
				return printTable(cmd, []string{"ID", "NAME", "COLOR", "DESCRIPTION"}, rows, func(r labelRow) []string {
					return []string{r.ID, r.Name, r.Color, r.Description}
				})
			})
		},
	}
	createCmd.Flags().StringVar(&createName, "name", "", "Label name")
	createCmd.Flags().StringVar(&createColor, "color", "", "Hex color (e.g. #22c55e)")
	createCmd.Flags().StringVar(&createDesc, "description", "", "Label description")

	var updName, updColor, updDesc string
	updateCmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a workspace label",
		Args:  uuidArgs("label-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			payload := map[string]any{}
			if cmd.Flags().Changed("name") {
				payload["name"] = updName
			}
			if cmd.Flags().Changed("color") {
				payload["color"] = updColor
			}
			if cmd.Flags().Changed("description") {
				payload["description"] = updDesc
			}
			if len(payload) == 0 {
				return emptyUpdateError("--name", "--color", "--description")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, "/api/labels/"+url.PathEscape(args[0]), payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []labelRow) error {
				return printTable(cmd, []string{"ID", "NAME", "COLOR", "DESCRIPTION"}, rows, func(r labelRow) []string {
					return []string{r.ID, r.Name, r.Color, r.Description}
				})
			})
		},
	}
	updateCmd.Flags().StringVar(&updName, "name", "", "Label name")
	updateCmd.Flags().StringVar(&updColor, "color", "", "Hex color")
	updateCmd.Flags().StringVar(&updDesc, "description", "", "Label description")

	cmd.AddCommand(listCmd, createCmd, updateCmd)
	return cmd
}

// --- Workflows ---

type workflowRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsDefault bool   `json:"is_default"`
}

func workflowCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "workflow", Short: "Inspect workspace workflows"}
	addOutputFlag(cmd)
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List workspace workflows",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Workflows json.RawMessage `json:"workflows"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/workflows", nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.Workflows, func(rows []workflowRow) error {
				return printTable(cmd, []string{"ID", "NAME", "DEFAULT"}, rows, func(r workflowRow) []string {
					return []string{r.ID, r.Name, fmt.Sprintf("%t", r.IsDefault)}
				})
			})
		},
	}
	getCmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show a workflow and its steps",
		Args:  uuidArgs("workflow-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/workflows/"+url.PathEscape(args[0]), nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []workflowRow) error {
				return printTable(cmd, []string{"ID", "NAME", "DEFAULT"}, rows, func(r workflowRow) []string {
					return []string{r.ID, r.Name, fmt.Sprintf("%t", r.IsDefault)}
				})
			})
		},
	}
	cmd.AddCommand(listCmd, getCmd)
	return cmd
}

// --- Saved Views ---

type viewRow struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Layout    string  `json:"layout"`
	Shared    bool    `json:"shared"`
	ProjectID *string `json:"project_id"`
}

func fetchViewIssues(ctx context.Context, client *Client, viewID string, limit int) (json.RawMessage, error) {
	var view struct {
		ProjectID *string `json:"project_id"`
		Filters   struct {
			StatusKey    []string `json:"status_key"`
			Priority     string   `json:"priority"`
			AssigneeType string   `json:"assignee_type"`
			AssigneeID   string   `json:"assignee_id"`
			ProjectID    string   `json:"project_id"`
			LabelID      string   `json:"label_id"`
			Query        string   `json:"q"`
			TypeKey      string   `json:"type_key"`
		} `json:"filters"`
	}
	if err := client.Do(ctx, http.MethodGet, "/api/issue-views/"+url.PathEscape(viewID), nil, &view); err != nil {
		return nil, err
	}
	q := url.Values{}
	for _, st := range view.Filters.StatusKey {
		if st != "" {
			q.Add("status_key", st)
		}
	}
	if view.Filters.Priority != "" {
		q.Set("priority", view.Filters.Priority)
	}
	if view.Filters.AssigneeType != "" {
		q.Set("assignee_type", view.Filters.AssigneeType)
	}
	if view.Filters.AssigneeID != "" {
		q.Set("assignee_id", view.Filters.AssigneeID)
	}
	if view.ProjectID != nil && *view.ProjectID != "" {
		q.Set("project_id", *view.ProjectID)
	} else if view.Filters.ProjectID != "" {
		q.Set("project_id", view.Filters.ProjectID)
	}
	if view.Filters.LabelID != "" {
		q.Set("label_id", view.Filters.LabelID)
	}
	if view.Filters.Query != "" {
		q.Set("q", view.Filters.Query)
	}
	if view.Filters.TypeKey != "" {
		q.Set("type_key", view.Filters.TypeKey)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	path := issuesPath
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var raw json.RawMessage
	if err := client.Do(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func viewCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "view", Short: "Manage saved issue views"}
	addOutputFlag(cmd)
	var listProjectID string
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List saved views visible to the originator",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := "/api/issue-views"
			if strings.TrimSpace(listProjectID) != "" {
				path += "?project_id=" + url.QueryEscape(strings.TrimSpace(listProjectID))
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Views json.RawMessage `json:"views"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.Views, func(rows []viewRow) error {
				return printTable(cmd, []string{"ID", "NAME", "LAYOUT", "SHARED"}, rows, func(r viewRow) []string {
					return []string{r.ID, r.Name, r.Layout, fmt.Sprintf("%t", r.Shared)}
				})
			})
		},
	}
	listCmd.Flags().StringVar(&listProjectID, "project", "", "Filter by project UUID")

	getCmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show a saved view",
		Args:  uuidArgs("view-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/issue-views/"+url.PathEscape(args[0]), nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []viewRow) error {
				return printTable(cmd, []string{"ID", "NAME", "LAYOUT", "SHARED"}, rows, func(r viewRow) []string {
					return []string{r.ID, r.Name, r.Layout, fmt.Sprintf("%t", r.Shared)}
				})
			})
		},
	}

	var issuesLimit int
	issuesCmd := &cobra.Command{
		Use:   "issues <id>",
		Short: "List issues matching a saved view",
		Args:  uuidArgs("view-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			raw, err := fetchViewIssues(cmd.Context(), client, args[0], issuesLimit)
			if err != nil {
				return err
			}
			if jsonOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			var env struct {
				Issues json.RawMessage `json:"issues"`
			}
			if err := json.Unmarshal(raw, &env); err != nil {
				return err
			}
			return printCollection(cmd, client, env.Issues, issueTablePrinter(cmd, client, false))
		},
	}
	issuesCmd.Flags().IntVar(&issuesLimit, "limit", 0, "Maximum issues to return")

	var createName, createLayout, createProject, createFilters string
	var createShared bool
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a saved issue view",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(createName) == "" {
				return usageError("--name is required")
			}
			var filters map[string]any
			if strings.TrimSpace(createFilters) == "" {
				filters = map[string]any{}
			} else if err := json.Unmarshal([]byte(createFilters), &filters); err != nil || filters == nil {
				return usageErrorf(
					"--filters must be a valid JSON object (for example '{\"status_keys\":[\"todo\"],\"priority\":\"high\"}'), got %q",
					truncateRejected(createFilters),
				)
			}
			payload := map[string]any{
				"name":    createName,
				"layout":  createLayout,
				"filters": filters,
				"shared":  createShared,
			}
			if strings.TrimSpace(createProject) != "" {
				payload["project_id"] = strings.TrimSpace(createProject)
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, "/api/issue-views", payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []viewRow) error {
				return printTable(cmd, []string{"ID", "NAME", "LAYOUT", "SHARED"}, rows, func(r viewRow) []string {
					return []string{r.ID, r.Name, r.Layout, fmt.Sprintf("%t", r.Shared)}
				})
			})
		},
	}
	createCmd.Flags().StringVar(&createName, "name", "", "View name")
	createCmd.Flags().StringVar(&createLayout, "layout", "list", "Layout: list, board, swimlane, table, or gantt")
	createCmd.Flags().StringVar(&createProject, "project", "", "Optional project UUID")
	createCmd.Flags().StringVar(&createFilters, "filters", "{}", "JSON object of view filters")
	createCmd.Flags().BoolVar(&createShared, "shared", false, "Share view with workspace")

	var updName, updLayout, updFilters string
	var updShared bool
	updateCmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a saved issue view",
		Args:  uuidArgs("view-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			payload := map[string]any{}
			if cmd.Flags().Changed("name") {
				payload["name"] = updName
			}
			if cmd.Flags().Changed("layout") {
				payload["layout"] = updLayout
			}
			if cmd.Flags().Changed("shared") {
				payload["shared"] = updShared
			}
			if cmd.Flags().Changed("filters") {
				var filters map[string]any
				if err := json.Unmarshal([]byte(updFilters), &filters); err != nil || filters == nil {
					return usageErrorf(
						"--filters must be a valid JSON object (for example '{\"status_keys\":[\"todo\"],\"priority\":\"high\"}'), got %q",
						truncateRejected(updFilters),
					)
				}
				payload["filters"] = filters
			}
			if len(payload) == 0 {
				return emptyUpdateError("--name", "--layout", "--filters", "--shared")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, "/api/issue-views/"+url.PathEscape(args[0]), payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []viewRow) error {
				return printTable(cmd, []string{"ID", "NAME", "LAYOUT", "SHARED"}, rows, func(r viewRow) []string {
					return []string{r.ID, r.Name, r.Layout, fmt.Sprintf("%t", r.Shared)}
				})
			})
		},
	}
	updateCmd.Flags().StringVar(&updName, "name", "", "View name")
	updateCmd.Flags().StringVar(&updLayout, "layout", "", "Layout: list, board, swimlane, table, or gantt")
	updateCmd.Flags().StringVar(&updFilters, "filters", "", "JSON object of view filters")
	updateCmd.Flags().BoolVar(&updShared, "shared", false, "Share view with workspace")

	cmd.AddCommand(listCmd, getCmd, issuesCmd, createCmd, updateCmd)
	return cmd
}

// --- Inbox (originator-scoped) ---

type inboxRow struct {
	ID              string    `json:"id"`
	Kind            string    `json:"kind"`
	IssueIdentifier string    `json:"issue_identifier"`
	ItemsCount      int       `json:"items_count"`
	Title           string    `json:"title"`
	ReadAt          *string   `json:"read_at"`
	CreatedAt       time.Time `json:"created_at"`
}

func inboxCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "inbox", Short: "Inspect and triage the originator's inbox",
		Long: "Each inbox row stands for the member's notifications on one issue. Acting on a row's id covers the issue's notifications in the same tab; unread marks only the latest one."}
	addOutputFlag(cmd)

	var tab string
	var limit int
	var unreadOnly bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List inbox items",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := url.Values{}
			if strings.TrimSpace(tab) != "" {
				q.Set("tab", strings.TrimSpace(tab))
			}
			if cmd.Flags().Changed("limit") {
				if limit < 1 || limit > 200 {
					return usageError("--limit must be between 1 and 200")
				}
				q.Set("limit", strconv.Itoa(limit))
			} else if unreadOnly {
				q.Set("limit", "200")
			}
			path := "/api/inbox"
			if enc := q.Encode(); enc != "" {
				path += "?" + enc
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &raw); err != nil {
				return err
			}
			if unreadOnly {
				filtered, err := filterUnreadInboxJSON(raw)
				if err != nil {
					return err
				}
				raw = filtered
			}
			if jsonOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			var env struct {
				Items json.RawMessage `json:"items"`
			}
			if err := json.Unmarshal(raw, &env); err != nil {
				return err
			}
			return printCollection(cmd, client, env.Items, func(rows []inboxRow) error {
				return printTable(cmd, []string{"ID", "KIND", "ISSUE", "COUNT", "READ", "TITLE"}, rows, func(r inboxRow) []string {
					read := "no"
					if r.ReadAt != nil && *r.ReadAt != "" {
						read = "yes"
					}
					return []string{r.ID, r.Kind, r.IssueIdentifier, strconv.Itoa(max(r.ItemsCount, 1)), read, r.Title}
				})
			})
		},
	}
	listCmd.Flags().StringVar(&tab, "tab", "inbox", "Inbox tab: inbox, snoozed, or archived")
	listCmd.Flags().IntVar(&limit, "limit", 0, "Maximum items to return (1 to 200)")
	listCmd.Flags().BoolVar(&unreadOnly, "unread", false, "Only show unread inbox items")

	countCmd := &cobra.Command{
		Use:   "count",
		Short: "Get unread inbox count",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/inbox/count", nil, &raw); err != nil {
				return err
			}
			return printJSON(cmd, client, raw)
		},
	}

	readAllCmd := &cobra.Command{
		Use:   "read-all",
		Short: "Mark all unread inbox items as read",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, "/api/inbox/read-all", nil, &raw); err != nil {
				return err
			}
			return printJSON(cmd, client, raw)
		},
	}

	inboxAction := func(use, short, suffix string) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <id>...",
			Short: short,
			Args:  uuidArgsAtLeastOne("inbox-item-id"),
			RunE: func(cmd *cobra.Command, args []string) error {
				client, err := workspaceClient(cmd, deps)
				if err != nil {
					return err
				}
				if len(args) == 1 {
					var raw json.RawMessage
					if err := client.Do(cmd.Context(), http.MethodPost, "/api/inbox/"+url.PathEscape(args[0])+"/"+suffix, nil, &raw); err != nil {
						return fmt.Errorf("inbox %s failed on %s (0 of 1 applied): %w", use, terminalText(args[0]), err)
					}
					return printJSON(cmd, client, raw)
				}
				items := make([]json.RawMessage, 0, len(args))
				for i, id := range args {
					var raw json.RawMessage
					if err := client.Do(cmd.Context(), http.MethodPost, "/api/inbox/"+url.PathEscape(id)+"/"+suffix, nil, &raw); err != nil {
						return fmt.Errorf("inbox %s failed on %s (%d of %d applied): %w", use, terminalText(id), i, len(args), err)
					}
					items = append(items, raw)
				}
				encoded, _ := json.Marshal(map[string]any{"items": items})
				return printJSON(cmd, client, encoded)
			},
		}
	}

	var snoozeUntil string
	snoozeCmd := &cobra.Command{
		Use:   "snooze <id>...",
		Short: "Snooze one or more inbox items until an RFC3339 timestamp or relative duration (30m, 3h, 1d, 1w)",
		Args:  uuidArgsAtLeastOne("inbox-item-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			untilRFC3339, err := parseSnoozeUntil(snoozeUntil, deps.Now())
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			payload := map[string]any{"until": untilRFC3339}
			if len(args) == 1 {
				var raw json.RawMessage
				if err := client.Do(cmd.Context(), http.MethodPost, "/api/inbox/"+url.PathEscape(args[0])+"/snooze", payload, &raw); err != nil {
					return fmt.Errorf("inbox snooze failed on %s (0 of 1 applied): %w", terminalText(args[0]), err)
				}
				return printJSON(cmd, client, raw)
			}
			items := make([]json.RawMessage, 0, len(args))
			for i, id := range args {
				var raw json.RawMessage
				if err := client.Do(cmd.Context(), http.MethodPost, "/api/inbox/"+url.PathEscape(id)+"/snooze", payload, &raw); err != nil {
					return fmt.Errorf("inbox snooze failed on %s (%d of %d applied): %w", terminalText(id), i, len(args), err)
				}
				items = append(items, raw)
			}
			encoded, _ := json.Marshal(map[string]any{"items": items})
			return printJSON(cmd, client, encoded)
		},
	}
	snoozeCmd.Flags().StringVar(&snoozeUntil, "until", "", "RFC3339 timestamp or relative duration (e.g. 30m, 3h, 1d, 1w)")

	cmd.AddCommand(
		listCmd,
		countCmd,
		readAllCmd,
		inboxAction("read", "Mark an inbox item read", "read"),
		inboxAction("unread", "Mark an inbox item unread", "unread"),
		inboxAction("archive", "Archive an inbox item", "archive"),
		inboxAction("unarchive", "Unarchive an inbox item", "unarchive"),
		snoozeCmd,
		inboxAction("unsnooze", "Unsnooze an inbox item", "unsnooze"),
	)
	return cmd
}

// --- Autopilots (originator-scoped) ---

type autopilotRow struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ExecutionMode  string `json:"execution_mode"`
	TriggerKind    string `json:"trigger_kind"`
	Enabled        bool   `json:"enabled"`
	CronExpression string `json:"cron_expression"`
}

func autopilotTableRow(r autopilotRow) []string {
	mode := r.ExecutionMode
	if mode == "" {
		mode = "create_issue"
	}
	return []string{r.ID, r.Name, mode, r.TriggerKind, fmt.Sprintf("%t", r.Enabled), r.CronExpression}
}

func autopilotCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "autopilot", Short: "Manage workspace autopilots"}
	addOutputFlag(cmd)

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List workspace autopilots",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Autopilots json.RawMessage `json:"autopilots"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/autopilots", nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.Autopilots, func(rows []autopilotRow) error {
				return printTable(cmd, []string{"ID", "NAME", "MODE", "TRIGGER", "ENABLED", "CRON"}, rows, autopilotTableRow)
			})
		},
	}

	getCmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show an autopilot",
		Args:  uuidArgs("autopilot-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/autopilots/"+url.PathEscape(args[0]), nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []autopilotRow) error {
				return printTable(cmd, []string{"ID", "NAME", "MODE", "TRIGGER", "ENABLED", "CRON"}, rows, autopilotTableRow)
			})
		},
	}

	var (
		cName, cDesc, cExecutionMode, cTrigger, cCron, cTZ, cProject, cAssigneeType, cAssigneeID, cTitleTmpl, cDescTmpl string
		cFilterPath, cFilterValue                                                                                       string
		cEnabled                                                                                                        bool
	)
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workspace autopilot",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(cName) == "" {
				return usageError("--name is required")
			}
			if strings.TrimSpace(cTrigger) == "" {
				return usageError("--trigger is required (schedule, webhook, or event)")
			}
			payload := map[string]any{
				"name":                       cName,
				"description":                cDesc,
				"trigger_kind":               cTrigger,
				"cron_expression":            cCron,
				"timezone":                   cTZ,
				"issue_title_template":       cTitleTmpl,
				"issue_description_template": cDescTmpl,
			}
			if cmd.Flags().Changed("execution-mode") {
				payload["execution_mode"] = strings.TrimSpace(cExecutionMode)
			}
			if cmd.Flags().Changed("payload-filter-path") {
				payload["payload_filter_path"] = cFilterPath
			}
			if cmd.Flags().Changed("payload-filter-value") {
				payload["payload_filter_value"] = cFilterValue
			}
			if cmd.Flags().Changed("enabled") {
				payload["enabled"] = cEnabled
			}
			if strings.TrimSpace(cProject) != "" {
				payload["project_id"] = strings.TrimSpace(cProject)
			}
			if strings.TrimSpace(cAssigneeType) != "" {
				payload["assignee_type"] = strings.TrimSpace(cAssigneeType)
			}
			if strings.TrimSpace(cAssigneeID) != "" {
				payload["assignee_id"] = strings.TrimSpace(cAssigneeID)
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, "/api/autopilots", payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []autopilotRow) error {
				return printTable(cmd, []string{"ID", "NAME", "MODE", "TRIGGER", "ENABLED", "CRON"}, rows, autopilotTableRow)
			})
		},
	}
	createCmd.Flags().StringVar(&cName, "name", "", "Autopilot name")
	createCmd.Flags().StringVar(&cDesc, "description", "", "Autopilot description")
	createCmd.Flags().StringVar(&cExecutionMode, "execution-mode", "create_issue", "Execution mode: create_issue or run_only")
	createCmd.Flags().StringVar(&cTrigger, "trigger", "schedule", "Trigger kind: schedule, webhook, or event")
	createCmd.Flags().BoolVar(&cEnabled, "enabled", true, "Whether autopilot is enabled")
	createCmd.Flags().StringVar(&cCron, "cron", "", "5-field cron expression for schedule autopilots")
	createCmd.Flags().StringVar(&cTZ, "timezone", "UTC", "IANA timezone (e.g. Asia/Shanghai)")
	createCmd.Flags().StringVar(&cProject, "project", "", "Optional project UUID")
	createCmd.Flags().StringVar(&cAssigneeType, "assignee-type", "", "Assignee type: agent, squad, or member")
	createCmd.Flags().StringVar(&cAssigneeID, "assignee-id", "", "Assignee UUID")
	createCmd.Flags().StringVar(&cTitleTmpl, "title-template", "", "Issue title template")
	createCmd.Flags().StringVar(&cDescTmpl, "description-template", "", "Issue description template")
	createCmd.Flags().StringVar(&cFilterPath, "payload-filter-path", "", "Webhook/event JSON path filter (e.g. action)")
	createCmd.Flags().StringVar(&cFilterValue, "payload-filter-value", "", "Expected value for payload filter")

	var (
		uName, uDesc, uExecutionMode, uCron, uTZ, uProject, uAssigneeType, uAssigneeID, uTitleTmpl, uDescTmpl string
		uFilterPath, uFilterValue                                                                             string
		uEnabled                                                                                              bool
	)
	updateCmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an autopilot",
		Args:  uuidArgs("autopilot-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			payload := map[string]any{}
			if cmd.Flags().Changed("name") {
				payload["name"] = uName
			}
			if cmd.Flags().Changed("description") {
				payload["description"] = uDesc
			}
			if cmd.Flags().Changed("execution-mode") {
				payload["execution_mode"] = strings.TrimSpace(uExecutionMode)
			}
			if cmd.Flags().Changed("enabled") {
				payload["enabled"] = uEnabled
			}
			if cmd.Flags().Changed("cron") {
				payload["cron_expression"] = uCron
			}
			if cmd.Flags().Changed("timezone") {
				payload["timezone"] = uTZ
			}
			if cmd.Flags().Changed("execution-mode") {
				payload["execution_mode"] = strings.TrimSpace(cExecutionMode)
			}
			if cmd.Flags().Changed("payload-filter-path") {
				payload["payload_filter_path"] = uFilterPath
			}
			if cmd.Flags().Changed("payload-filter-value") {
				payload["payload_filter_value"] = uFilterValue
			}
			if cmd.Flags().Changed("project") {
				if uProject == "none" || uProject == "" {
					payload["project_id"] = nil
				} else {
					payload["project_id"] = uProject
				}
			}
			if cmd.Flags().Changed("assignee-type") {
				payload["assignee_type"] = uAssigneeType
			}
			if cmd.Flags().Changed("assignee-id") {
				if uAssigneeID == "none" || uAssigneeID == "" {
					payload["assignee_id"] = nil
				} else {
					payload["assignee_id"] = uAssigneeID
				}
			}
			if cmd.Flags().Changed("title-template") {
				payload["issue_title_template"] = uTitleTmpl
			}
			if cmd.Flags().Changed("description-template") {
				payload["issue_description_template"] = uDescTmpl
			}
			if len(payload) == 0 {
				return emptyUpdateError(
					"--name", "--description", "--execution-mode", "--enabled", "--cron", "--timezone",
					"--payload-filter-path", "--payload-filter-value", "--project", "--assignee-type",
					"--assignee-id", "--title-template", "--description-template",
				)
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, "/api/autopilots/"+url.PathEscape(args[0]), payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []autopilotRow) error {
				return printTable(cmd, []string{"ID", "NAME", "MODE", "TRIGGER", "ENABLED", "CRON"}, rows, autopilotTableRow)
			})
		},
	}
	updateCmd.Flags().StringVar(&uName, "name", "", "Autopilot name")
	updateCmd.Flags().StringVar(&uDesc, "description", "", "Autopilot description")
	updateCmd.Flags().StringVar(&uExecutionMode, "execution-mode", "", "Execution mode: create_issue or run_only")
	updateCmd.Flags().BoolVar(&uEnabled, "enabled", true, "Whether autopilot is enabled")
	updateCmd.Flags().StringVar(&uCron, "cron", "", "5-field cron expression")
	updateCmd.Flags().StringVar(&uTZ, "timezone", "", "IANA timezone")
	updateCmd.Flags().StringVar(&uProject, "project", "", "Project UUID or none")
	updateCmd.Flags().StringVar(&uAssigneeType, "assignee-type", "", "Assignee type: agent, squad, or member")
	updateCmd.Flags().StringVar(&uAssigneeID, "assignee-id", "", "Assignee UUID or none")
	updateCmd.Flags().StringVar(&uTitleTmpl, "title-template", "", "Issue title template")
	updateCmd.Flags().StringVar(&uDescTmpl, "description-template", "", "Issue description template")
	updateCmd.Flags().StringVar(&uFilterPath, "payload-filter-path", "", "Webhook/event JSON path filter")
	updateCmd.Flags().StringVar(&uFilterValue, "payload-filter-value", "", "Expected value for payload filter")

	var (
		previewExpr string
		previewTZ   string
	)
	cronPreviewCmd := &cobra.Command{
		Use:   "cron-preview --expr <cron> [--timezone <iana>]",
		Short: "Validate a cron expression and preview its next 5 firing times",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(previewExpr) == "" {
				return usageError("--expr is required")
			}
			q := url.Values{}
			q.Set("expr", strings.TrimSpace(previewExpr))
			if strings.TrimSpace(previewTZ) != "" {
				q.Set("tz", strings.TrimSpace(previewTZ))
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/autopilots/cron-preview?"+q.Encode(), nil, &raw); err != nil {
				return err
			}
			return printJSON(cmd, client, raw)
		},
	}
	cronPreviewCmd.Flags().StringVar(&previewExpr, "expr", "", "5-field cron expression")
	cronPreviewCmd.Flags().StringVar(&previewTZ, "timezone", "", "IANA timezone (e.g. Asia/Shanghai)")

	triggerCmd := &cobra.Command{
		Use:   "trigger <id>",
		Short: "Manually trigger an autopilot run",
		Args:  uuidArgs("autopilot-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, "/api/autopilots/"+url.PathEscape(args[0])+"/trigger", map[string]any{}, &raw); err != nil {
				return err
			}
			return printJSON(cmd, client, raw)
		},
	}

	var runsLimit int
	runsCmd := &cobra.Command{
		Use:   "runs <id>",
		Short: "List execution runs for an autopilot",
		Args:  uuidArgs("autopilot-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "/api/autopilots/" + url.PathEscape(args[0]) + "/runs"
			if cmd.Flags().Changed("limit") {
				if runsLimit < 1 || runsLimit > 200 {
					return usageError("--limit must be between 1 and 200")
				}
				path += "?limit=" + strconv.Itoa(runsLimit)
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
	runsCmd.Flags().IntVar(&runsLimit, "limit", 0, "Maximum runs to return (1 to 200)")

	cmd.AddCommand(listCmd, getCmd, createCmd, updateCmd, triggerCmd, runsCmd, cronPreviewCmd)
	return cmd
}

func filterUnreadInboxJSON(raw json.RawMessage) (json.RawMessage, error) {
	var env map[string]json.RawMessage
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	var items []json.RawMessage
	if rawItems, ok := env["items"]; ok {
		if err := json.Unmarshal(rawItems, &items); err != nil {
			return nil, err
		}
	}
	unread := make([]json.RawMessage, 0, len(items))
	for _, item := range items {
		var meta struct {
			ReadAt *string `json:"read_at"`
		}
		if err := json.Unmarshal(item, &meta); err == nil && (meta.ReadAt == nil || *meta.ReadAt == "") {
			unread = append(unread, item)
		}
	}
	encodedItems, err := json.Marshal(unread)
	if err != nil {
		return nil, err
	}
	env["items"] = encodedItems
	return json.Marshal(env)
}

func parseSnoozeUntil(raw string, now time.Time) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", usageError("--until is required (RFC3339 timestamp or duration such as 30m, 3h, 1d, 1w)")
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		return ts.UTC().Format(time.RFC3339), nil
	}
	if len(s) >= 2 {
		unit := s[len(s)-1]
		numStr := s[:len(s)-1]
		if n, err := strconv.Atoi(numStr); err == nil && n > 0 {
			switch unit {
			case 'm', 'M':
				return now.UTC().Add(time.Duration(n) * time.Minute).Format(time.RFC3339), nil
			case 'h', 'H':
				return now.UTC().Add(time.Duration(n) * time.Hour).Format(time.RFC3339), nil
			case 'd', 'D':
				return now.UTC().Add(time.Duration(n) * 24 * time.Hour).Format(time.RFC3339), nil
			case 'w', 'W':
				return now.UTC().Add(time.Duration(n) * 7 * 24 * time.Hour).Format(time.RFC3339), nil
			}
		}
	}
	return "", usageError("--until must be an RFC3339 timestamp or positive relative duration (e.g. 30m, 3h, 1d, 1w)")
}
