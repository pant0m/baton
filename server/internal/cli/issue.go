package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const issuesPath = "/api/issues"

var issueColumns = []string{"IDENTIFIER", "STATUS", "PRIORITY", "ASSIGNEE", "TITLE"}

type issueRow struct {
	Identifier  string
	StatusKey   string `json:"status_key"`
	Priority    string
	Assignee    *apiPerson
	Title       string
	Description string
	WaitingOn   []issueDependencyRow `json:"waiting_on"`
	Duplicates  []struct {
		Identifier string `json:"identifier"`
		Title      string `json:"title"`
		StatusKey  string `json:"status_key"`
	} `json:"duplicates"`
	Reactions []struct {
		Emoji string `json:"emoji"`
		Count int    `json:"count"`
	} `json:"reactions"`
	CompletionReview *struct {
		Rule               string `json:"rule"`
		RequestedStatusKey string `json:"requested_status_key"`
		StatusKey          string `json:"status_key"`
		Pending            bool   `json:"pending,omitempty"`
		DeliverySubmitted  bool   `json:"delivery_submitted"`
		NextStep           string `json:"next_step"`
	} `json:"completion_review"`
}

type apiPerson struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func (person *apiPerson) label() string {
	if person == nil {
		return "none"
	}
	return person.Type + ":" + person.ID
}

func printIssueTable(cmd *cobra.Command, rows []issueRow, names *actorNames) error {
	return printTable(cmd, issueColumns, rows, func(issue issueRow) []string {
		return []string{issue.Identifier, issue.StatusKey, issue.Priority, names.label(issue.Assignee), issue.Title}
	})
}

func issueTablePrinter(cmd *cobra.Command, client *Client, showDescription bool) func([]issueRow) error {
	return func(rows []issueRow) error {
		if err := printIssueTable(cmd, rows, client.actorNames(cmd.Context())); err != nil {
			return err
		}
		if showDescription && rows[0].Description != "" {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nDescription: %s\n", tableText(rows[0].Description)); err != nil {
				return err
			}
		}
		if showDescription && len(rows[0].WaitingOn) > 0 {
			var identifiers []string
			for _, dep := range rows[0].WaitingOn {
				label := tableText(dep.Identifier)
				if dep.State == "cancelled" {
					label += " (cancelled)"
				}
				identifiers = append(identifiers, label)
			}
			prerequisite := "prerequisites"
			if len(identifiers) == 1 {
				prerequisite = "prerequisite"
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nWaiting on %d %s: %s\n", len(identifiers), prerequisite, strings.Join(identifiers, ", ")); err != nil {
				return err
			}
		}
		if showDescription && len(rows[0].Duplicates) > 0 {
			var labels []string
			for _, dup := range rows[0].Duplicates {
				label := tableText(dup.Identifier)
				if dup.StatusKey != "" {
					label += " (" + tableText(dup.StatusKey) + ")"
				}
				if dup.Title != "" {
					label += " " + tableText(dup.Title)
				}
				labels = append(labels, label)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nMarked as duplicate of this (%d): %s\n", len(labels), strings.Join(labels, ", ")); err != nil {
				return err
			}
		}
		if showDescription && len(rows[0].Reactions) > 0 {
			var parts []string
			for _, r := range rows[0].Reactions {
				parts = append(parts, fmt.Sprintf("%s %d", tableText(r.Emoji), r.Count))
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nReactions: %s\n", strings.Join(parts, ", ")); err != nil {
				return err
			}
		}
		if len(rows) == 1 && rows[0].CompletionReview != nil && rows[0].CompletionReview.NextStep != "" {
			cr := rows[0].CompletionReview
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\n%s\n", cr.NextStep); err != nil {
				return err
			}
		}
		return nil
	}
}

func issuePath(ref string) string {
	return issuesPath + "/" + url.PathEscape(ref)
}

func issueEditDescriptionCommand(deps Deps) *cobra.Command {
	var oldText, newText string
	var revision, descriptionRevision int32
	cmd := &cobra.Command{
		Use:   "edit-description <id|identifier>",
		Short: "Surgically replace an exact substring in an issue description",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("old") || oldText == "" {
				return usageError("--old is required and must be non-empty")
			}
			if !cmd.Flags().Changed("new") {
				return usageError("--new is required")
			}
			payload := map[string]any{"old_text": oldText, "new_text": newText}
			if cmd.Flags().Changed("revision") {
				if revision < 1 {
					return usageError("--revision must be at least 1")
				}
				payload["revision"] = revision
			}
			if cmd.Flags().Changed("description-revision") {
				if descriptionRevision < 1 {
					return usageError("--description-revision must be at least 1")
				}
				payload["description_revision"] = descriptionRevision
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, issuePath(args[0])+"/description", payload, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, issueTablePrinter(cmd, client, true))
		},
	}
	cmd.Flags().StringVar(&oldText, "old", "", "Exact text to replace (must match uniquely)")
	cmd.Flags().StringVar(&newText, "new", "", "Replacement text")
	cmd.Flags().Int32Var(&revision, "revision", 0, "Expected issue revision for optimistic concurrency")
	cmd.Flags().Int32Var(&descriptionRevision, "description-revision", 0, "Expected description revision; title changes do not affect it")
	return cmd
}

func issueDeleteCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id|identifier>",
		Short: "Delete an issue (agent run tokens may only delete issues they created)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			if err := client.Do(cmd.Context(), http.MethodDelete, issuePath(args[0]), nil, nil); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				raw, _ := json.Marshal(map[string]any{"deleted": true, "issue": args[0]})
				return printJSON(cmd, client, raw)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Deleted %s\n", terminalText(args[0]))
			return err
		},
	}
}

func issueDuplicateCommand(deps Deps) *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use:   "duplicate <id|identifier> [target-id|identifier]",
		Short: "Mark an issue as a duplicate of another issue (or clear with --clear)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var dupOf any
			if clear {
				if len(args) == 2 {
					return usageError("cannot specify a target issue with --clear")
				}
				dupOf = nil
			} else {
				if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
					return usageError("specify target issue or --clear")
				}
				dupOf = strings.TrimSpace(args[1])
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, issuePath(args[0])+"/duplicate", map[string]any{"duplicate_of": dupOf}, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, issueTablePrinter(cmd, client, false))
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "Clear duplicate link")
	return cmd
}

func issueReactCommand(deps Deps) *cobra.Command {
	var remove bool
	cmd := &cobra.Command{
		Use:   "react <id|identifier> <emoji>",
		Short: "Toggle or remove an emoji reaction on an issue",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			emoji := strings.TrimSpace(args[1])
			if emoji == "" {
				return usageError("emoji must be non-empty")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if remove {
				if err := client.Do(cmd.Context(), http.MethodDelete, issuePath(args[0])+"/reactions/"+url.PathEscape(emoji), nil, &raw); err != nil {
					return err
				}
			} else {
				if err := client.Do(cmd.Context(), http.MethodPost, issuePath(args[0])+"/reactions", map[string]any{"emoji": emoji}, &raw); err != nil {
					return err
				}
			}
			if jsonOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			var res struct {
				Reactions []struct {
					Emoji string `json:"emoji"`
					Count int    `json:"count"`
				} `json:"reactions"`
			}
			if err := json.Unmarshal(raw, &res); err != nil {
				return err
			}
			if len(res.Reactions) == 0 {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "No reactions")
				return err
			}
			var parts []string
			for _, r := range res.Reactions {
				parts = append(parts, fmt.Sprintf("%s %d", tableText(r.Emoji), r.Count))
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", strings.Join(parts, ", "))
			return err
		},
	}
	cmd.Flags().BoolVar(&remove, "remove", false, "Remove reaction instead of toggling")
	return cmd
}

func resolveSubscriberUserID(cmd *cobra.Command, client *Client, value string) (string, error) {
	v := strings.TrimSpace(value)
	if v == "me" {
		if client.runAuthenticated() {
			return "", authError("subscriber 'me' requires a personal login")
		}
		me, err := client.me(cmd.Context())
		if err != nil {
			return "", err
		}
		id, err := uuid.Parse(me.User.ID)
		if err != nil {
			return "", errors.New("the API profile has no valid user ID")
		}
		return id.String(), nil
	}
	id, err := uuid.Parse(v)
	if err != nil || id == uuid.Nil {
		return "", usageError("user-id must be 'me' or a valid UUID")
	}
	return id.String(), nil
}

func issueSubscribersCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "subscribers",
		Aliases: []string{"subscriber"},
		Short:   "List or manage subscribers on an issue",
	}
	listCmd := &cobra.Command{
		Use:   "list <id|identifier>",
		Short: "List subscribers of an issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var issue struct {
				SubscriberIDs []string `json:"subscriber_ids"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, issuePath(args[0]), nil, &issue); err != nil {
				return err
			}
			if issue.SubscriberIDs == nil {
				issue.SubscriberIDs = []string{}
			}
			if jsonOutput(cmd) {
				raw, _ := json.Marshal(map[string]any{"subscriber_ids": issue.SubscriberIDs})
				return printJSON(cmd, client, raw)
			}
			names := client.actorNames(cmd.Context())
			return printTable(cmd, []string{"USER_ID", "NAME"}, issue.SubscriberIDs, func(id string) []string {
				return []string{id, names.label(&apiPerson{Type: "member", ID: id})}
			})
		},
	}
	manage := func(use, short, method string) *cobra.Command {
		return &cobra.Command{
			Use:   use,
			Short: short,
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				client, err := workspaceClient(cmd, deps)
				if err != nil {
					return err
				}
				userID, err := resolveSubscriberUserID(cmd, client, args[1])
				if err != nil {
					return err
				}
				var raw json.RawMessage
				if err := client.Do(cmd.Context(), method, issuePath(args[0])+"/subscribers/"+url.PathEscape(userID), nil, &raw); err != nil {
					return err
				}
				if jsonOutput(cmd) {
					return printJSON(cmd, client, raw)
				}
				action := "Subscribed"
				if method == http.MethodDelete {
					action = "Unsubscribed"
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s %s on %s\n", action, terminalText(userID), terminalText(args[0]))
				return err
			},
		}
	}
	cmd.AddCommand(
		listCmd,
		manage("add <id|identifier> <user-id|me>", "Subscribe a workspace member to an issue", http.MethodPut),
		manage("remove <id|identifier> <user-id|me>", "Unsubscribe a workspace member from an issue", http.MethodDelete),
	)
	return cmd
}

func issueRunsCommand(deps Deps) *cobra.Command {
	var status string
	var limit int
	var includeDescendants bool
	cmd := &cobra.Command{
		Use:   "runs <id|identifier>",
		Short: "List runs for an issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			q := url.Values{}
			if strings.TrimSpace(status) != "" {
				q.Set("status", strings.TrimSpace(status))
			}
			if cmd.Flags().Changed("limit") {
				if limit < 1 || limit > 200 {
					return usageError("--limit must be between 1 and 200")
				}
				q.Set("limit", fmt.Sprintf("%d", limit))
			}
			if includeDescendants {
				q.Set("include_descendants", "true")
			}
			path := issuePath(args[0]) + "/runs"
			if enc := q.Encode(); enc != "" {
				path += "?" + enc
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Runs json.RawMessage `json:"runs"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.Runs, func(rows []runRow) error {
				if includeDescendants {
					return printTable(cmd, runDescendantColumns, rows, func(r runRow) []string { return r.cellsWithIssue() })
				}
				return printTable(cmd, runColumns, rows, func(r runRow) []string { return r.cells() })
			})
		},
	}
	cmd.Flags().StringVar(&status, "status", "", "Filter by run status")
	cmd.Flags().IntVar(&limit, "limit", 0, "Maximum runs to return (1 to 200)")
	cmd.Flags().BoolVar(&includeDescendants, "include-descendants", false, "Include runs of sub-issues")
	return cmd
}

type pullRequestRow struct {
	ID         string `json:"id"`
	Provider   string `json:"provider"`
	Repository string `json:"repository"`
	Number     int    `json:"number"`
	State      string `json:"state"`
	Title      string `json:"title"`
	URL        string `json:"url"`
}

func (r pullRequestRow) cells() []string {
	num := ""
	if r.Number > 0 {
		num = fmt.Sprintf("#%d", r.Number)
	}
	return []string{r.ID, r.State, r.Repository + num, r.Title, r.URL}
}

func issueChildrenCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "children <id|identifier>",
		Short: "List direct child sub-issues of an issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Issues json.RawMessage `json:"issues"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, issuePath(args[0])+"/children", nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.Issues, func(rows []issueRow) error {
				return printIssueTable(cmd, rows, client.actorNames(cmd.Context()))
			})
		},
	}
}

func issuePullRequestsCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:     "pull-requests <id|identifier>",
		Aliases: []string{"prs"},
		Short:   "List pull requests linked to an issue",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				PullRequests json.RawMessage `json:"pull_requests"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, issuePath(args[0])+"/pull-requests", nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.PullRequests, tablePrinter[pullRequestRow](cmd, []string{"ID", "STATE", "PR", "TITLE", "URL"}))
		},
	}
}

func resolveIssueUUIDs(ctx context.Context, client *Client, refs []string) ([]string, error) {
	ids := make([]string, 0, len(refs))
	for _, raw := range refs {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			return nil, usageError("issue reference must be non-empty")
		}
		if parsed, err := uuid.Parse(ref); err == nil && parsed != uuid.Nil {
			ids = append(ids, parsed.String())
			continue
		}
		var item struct {
			ID uuid.UUID `json:"id"`
		}
		if err := client.Do(ctx, http.MethodGet, issuePath(ref), nil, &item); err != nil {
			return nil, fmt.Errorf("resolve issue %s: %w", ref, err)
		}
		if item.ID == uuid.Nil {
			return nil, fmt.Errorf("issue %s returned no UUID", ref)
		}
		ids = append(ids, item.ID.String())
	}
	return ids, nil
}

func issueBatchCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "batch", Short: "Batch operations on multiple issues"}
	var (
		statusKey string
		priority  string
		assignee  string
		project   string
		addLabels []string
	)
	updateCmd := &cobra.Command{
		Use:   "update <id|identifier>...",
		Short: "Batch-update status, priority, assignee, project, or labels across up to 100 issues",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 100 {
				return usageError("at most 100 issues may be updated in one batch")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			payload := map[string]any{"action": "update"}
			changed := false
			if cmd.Flags().Changed("status") {
				payload["status_key"] = statusKey
				changed = true
			}
			if cmd.Flags().Changed("priority") {
				payload["priority"] = priority
				changed = true
			}
			if cmd.Flags().Changed("assignee") {
				person, err := resolveAssignee(cmd, client, assignee)
				if err != nil {
					return err
				}
				if person == nil {
					payload["clear_assignee"] = true
				} else {
					payload["assignee_type"] = person.Type
					payload["assignee_id"] = person.ID
				}
				changed = true
			}
			if cmd.Flags().Changed("project") {
				p := strings.TrimSpace(project)
				if p == "" || p == "none" {
					payload["clear_project"] = true
				} else {
					parsed, err := uuid.Parse(p)
					if err != nil || parsed == uuid.Nil {
						return usageError("--project must be a project UUID or none")
					}
					payload["project_id"] = parsed.String()
				}
				changed = true
			}
			if len(addLabels) > 0 {
				labelUUIDs := make([]string, 0, len(addLabels))
				for _, raw := range addLabels {
					id, err := uuid.Parse(strings.TrimSpace(raw))
					if err != nil || id == uuid.Nil {
						return usageError("--add-label must be a valid label UUID")
					}
					labelUUIDs = append(labelUUIDs, id.String())
				}
				payload["add_label_ids"] = labelUUIDs
				changed = true
			}
			if !changed {
				return usageError("provide at least one update flag (--status, --priority, --assignee, --project, or --add-label)")
			}
			ids, err := resolveIssueUUIDs(cmd.Context(), client, args)
			if err != nil {
				return err
			}
			payload["issue_ids"] = ids
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, issuesPath+"/batch", payload, &raw); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			if summary, ok := formatBatchUpdateSummary(raw, client.redact); ok {
				_, err := fmt.Fprint(cmd.OutOrStdout(), summary)
				return err
			}
			return printJSON(cmd, client, raw)
		},
	}
	updateCmd.Flags().StringVar(&statusKey, "status", "", "Target workflow status key")
	updateCmd.Flags().StringVar(&priority, "priority", "", "Target priority (urgent, high, medium, low, none)")
	updateCmd.Flags().StringVar(&assignee, "assignee", "", "Set assignee (me, none, member:<uuid>, agent:<uuid>, or squad:<uuid>)")
	updateCmd.Flags().StringVar(&project, "project", "", "Project UUID or none")
	updateCmd.Flags().StringArrayVar(&addLabels, "add-label", nil, "Label UUID to attach (repeatable)")
	cmd.AddCommand(updateCmd)
	return cmd
}

func formatBatchUpdateSummary(raw json.RawMessage, redact func(string) string) (string, bool) {
	var res struct {
		UpdatedIDs []string `json:"updated_ids"`
		Skipped    []struct {
			ID         string `json:"id"`
			Identifier string `json:"identifier"`
			Reason     string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || (res.UpdatedIDs == nil && res.Skipped == nil) {
		return "", false
	}
	if redact == nil {
		redact = redactTokens
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Updated %d, skipped %d\n", len(res.UpdatedIDs), len(res.Skipped))
	for _, sk := range res.Skipped {
		ref := strings.TrimSpace(sk.Identifier)
		if ref == "" {
			ref = strings.TrimSpace(sk.ID)
		}
		fmt.Fprintf(&b, "Skipped %s: %s\n", terminalText(redact(ref)), terminalText(redact(sk.Reason)))
	}
	return b.String(), true
}

func issueCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "issue", Short: "Manage issues"}
	addOutputFlag(cmd)
	cmd.AddCommand(issueAggregateCommand(deps), issueListCommand(deps), issueCreateCommand(deps), issueUpdateCommand(deps), issueEditDescriptionCommand(deps), issueDeleteCommand(deps), issueDuplicateCommand(deps), issueReactCommand(deps), issueSubscribersCommand(deps), issueRunsCommand(deps), issueChildrenCommand(deps), issuePullRequestsCommand(deps), issueBatchCommand(deps), issueStatusCommand(deps), issueAssignCommand(deps), issueCIReportCommand(deps), issueCheckpointCommand(deps), commentCommand(deps), issueDependencyCommand(deps), issuePropertyCommand(deps), &cobra.Command{
		Use:   "get <id|identifier>",
		Short: "Show an issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			issue, err := getIssueWithDependencies(cmd.Context(), client, args[0])
			if err != nil {
				return err
			}
			return printResource(cmd, client, issue, issueTablePrinter(cmd, client, true))
		},
	})
	return cmd
}

func issueListCommand(deps Deps) *cobra.Command {
	var statuses []string
	var project, assignee string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workspace issues",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 || limit > 200 {
				return usageError("--limit must be 1 to 200")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}

			query := url.Values{"limit": {strconv.Itoa(limit)}}
			for _, status := range statuses {
				query.Add("status_key", status)
			}
			if cmd.Flags().Changed("project") {
				query.Set("project_id", project)
			}
			if cmd.Flags().Changed("assignee") {
				person, err := resolveAssignee(cmd, client, assignee)
				if err != nil {
					return err
				}
				query.Set("assignee", person.label())
			}
			var result struct {
				Issues     json.RawMessage `json:"issues"`
				NextCursor *string         `json:"next_cursor"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, issuesPath+"?"+query.Encode(), nil, &result); err != nil {
				return err
			}
			if err := printCollection(cmd, client, result.Issues, issueTablePrinter(cmd, client, false)); err != nil {
				return err
			}
			if result.NextCursor != nil {
				_, err := fmt.Fprintln(cmd.ErrOrStderr(), "More issues exist. Raise --limit to see more.")
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&statuses, "status", nil, "Filter by status key (repeatable)")
	cmd.Flags().StringVar(&project, "project", "", "Filter by project UUID or none")
	cmd.Flags().StringVar(&assignee, "assignee", "", "Filter by assignee (me, none, member:<uuid>, agent:<uuid>, or squad:<uuid>)")
	cmd.Flags().IntVar(&limit, "limit", 50, "Maximum issues to return (1 to 200)")
	return cmd
}

// issueDoneCheck is one done check as the issue routes accept it.
type issueDoneCheck struct {
	Name           string `json:"name"`
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

func parsePositiveDoneCheckSeconds(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	seconds, err := strconv.Atoi(raw)
	if err != nil || seconds < 1 {
		return 0, false
	}
	return seconds, true
}

// parseDoneCheckFlags reads NAME=COMMAND or NAME:SECONDS=COMMAND values. The
// first = ends the name, so the command may contain more.
func parseDoneCheckFlags(values []string) ([]issueDoneCheck, error) {
	checks := make([]issueDoneCheck, 0, len(values))
	for _, value := range values {
		name, command, ok := strings.Cut(value, "=")
		if !ok {
			return nil, usageErrorf("--done-check must be NAME=COMMAND or NAME:SECONDS=COMMAND (for example test:120=\"go test ./...\"), got %q", truncateRejected(value))
		}
		check := issueDoneCheck{Name: name, Command: command}
		if colon := strings.LastIndexByte(name, ':'); colon >= 0 {
			rawName, rawSeconds := name[:colon], name[colon+1:]
			seconds, validSeconds := parsePositiveDoneCheckSeconds(rawSeconds)
			if !validSeconds {
				return nil, usageErrorf("invalid --done-check timeout %q in %q: expected NAME=COMMAND or NAME:SECONDS=COMMAND where SECONDS is a whole number of seconds from 5 to 600 (for example test:120=\"go test ./...\")", truncateRejected(rawSeconds), truncateRejected(value))
			}
			if strings.Contains(rawName, ":") {
				return nil, usageErrorf("invalid --done-check name %q in %q: name must not contain ':' (expected NAME=COMMAND or NAME:SECONDS=COMMAND, for example test:120=\"go test ./...\")", truncateRejected(rawName), truncateRejected(value))
			}
			check.Name, check.TimeoutSeconds = rawName, seconds
		}
		if strings.TrimSpace(check.Name) == "" || strings.TrimSpace(command) == "" {
			return nil, usageErrorf("--done-check must be NAME=COMMAND or NAME:SECONDS=COMMAND (for example test:120=\"go test ./...\"), got %q", truncateRejected(value))
		}
		checks = append(checks, check)
	}
	return checks, nil
}

func issueCreateCommand(deps Deps) *cobra.Command {
	var dependsOn, attachmentValues, doneChecks []string
	cmd := &cobra.Command{
		Use:   "create --title <title> [--description <text>|--description-file <path>|--body-file <path>|-] [--attachment <path|uuid>]...",
		Short: "Create an issue",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			description, err := readIssueDescriptionSource(cmd, args)
			if err != nil {
				return err
			}
			attachments, err := parseAttachmentArgs(attachmentValues)
			if err != nil {
				return err
			}
			assigneeChanged := cmd.Flags().Changed("assignee")
			assigneeSquadChanged := cmd.Flags().Changed("assignee-squad")
			squadChanged := cmd.Flags().Changed("squad")
			assigneeFlags := 0
			for _, changed := range []bool{assigneeChanged, assigneeSquadChanged, squadChanged} {
				if changed {
					assigneeFlags++
				}
			}
			if assigneeFlags > 1 {
				return usageError("choose at most one of --assignee, --assignee-squad, or --squad")
			}

			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}

			input := map[string]any{"title": cmd.Flag("title").Value.String()}
			if len(doneChecks) > 0 {
				checks, err := parseDoneCheckFlags(doneChecks)
				if err != nil {
					return err
				}
				input["done_checks"] = checks
			}
			if len(dependsOn) > 0 {
				input["depends_on"] = dependsOn
			}
			// An attachment UUID names a chat file the new issue copies.
			if ids := attachments.uuids().ids(); len(ids) > 0 {
				input["attachment_ids"] = ids
			}
			for flag, field := range map[string]string{"status": "status_key", "priority": "priority", "project": "project_id"} {
				if cmd.Flags().Changed(flag) {
					input[field] = cmd.Flag(flag).Value.String()
				}
			}
			if input["project_id"] == "none" {
				input["project_id"] = nil
			}
			if assigneeChanged {
				input["assignee"], err = resolveAssignee(cmd, client, cmd.Flag("assignee").Value.String())
				if err != nil {
					return err
				}
			} else if assigneeSquadChanged || squadChanged {
				flagName := "assignee-squad"
				if squadChanged {
					flagName = "squad"
				}
				raw := strings.TrimSpace(cmd.Flag(flagName).Value.String())
				raw = strings.TrimPrefix(raw, "squad:")
				id, parseErr := uuid.Parse(raw)
				if parseErr != nil {
					return usageErrorf("--%s must be a squad UUID", flagName)
				}
				input["assignee"] = &apiPerson{Type: "squad", ID: id.String()}
			}
			if cmd.Flags().Changed("parent") {
				input["parent_id"], err = resolveParent(cmd, client, cmd.Flag("parent").Value.String())
				if err != nil {
					return err
				}
			}
			if err := publishMarkdown(cmd.Context(), client, "description", description, attachments, nil, attachLocalFilesHint); err != nil {
				return err
			}
			if description != nil {
				input["description"] = *description
			}
			if ids := attachments.files().ids(); len(ids) > 0 {
				input["description_attachment_ids"] = ids
			}
			return requestIssue(cmd, client, http.MethodPost, issuesPath, input)
		},
	}
	cmd.Flags().String("title", "", "Issue title")
	_ = cmd.MarkFlagRequired("title")
	cmd.Flags().String("description", "", "Issue description")
	cmd.Flags().String("description-file", "", "Read the description from a file")
	cmd.Flags().String("body-file", "", "Read the description from a file (alias for --description-file)")
	cmd.Flags().String("project", "", "Project UUID or none (personal login, Chief of Staff, squad leader, or chat issue-creation runs)")
	cmd.Flags().String("status", "", "Initial status key (list keys with baton status list)")
	cmd.Flags().String("priority", "", "Issue priority (urgent, high, medium, low, or none)")
	cmd.Flags().String("parent", "", "Parent issue UUID or identifier")
	cmd.Flags().StringArrayVar(&attachmentValues, "attachment", nil, "Carry a chat attachment UUID, or attach a local file that inline description links can name (repeatable)")
	cmd.Flags().StringArrayVar(&dependsOn, "depends-on", nil, "Prerequisite issue identifier or UUID (repeatable; personal login, Chief of Staff, or squad leader runs)")
	cmd.Flags().String("assignee", "", "Set the assignee (me, none, member:<uuid>, agent:<uuid>, or squad:<uuid>; personal login, Chief of Staff, or squad leader runs)")
	cmd.Flags().String("assignee-squad", "", "Assign the issue to a squad UUID")
	cmd.Flags().String("squad", "", "Assign the issue to a squad UUID (alias for --assignee-squad)")
	cmd.Flags().StringArrayVar(&doneChecks, "done-check", nil, doneCheckFlagUsage)
	return cmd
}

const doneCheckFlagUsage = "Done check as NAME=COMMAND or NAME:SECONDS=COMMAND; Baton runs it before a run completes (repeatable, at most 3)"

func readIssueDescriptionSource(cmd *cobra.Command, args []string) (*string, error) {
	if !cmd.Flags().Changed("body-file") {
		return readTextSource(cmd, "description", args, false)
	}
	if cmd.Flags().Changed("description") || cmd.Flags().Changed("description-file") || len(args) > 0 {
		return nil, usageError("choose one source for description: --description, --description-file, --body-file, or - for stdin")
	}
	return readTextFile(cmd.Flag("body-file").Value.String(), "description file")
}

type issueTextUpdate struct {
	Description *string `json:"description,omitempty"`
	Revision    *int32  `json:"revision,omitempty"`
	Title       *string `json:"title,omitempty"`
	// DoneChecks replaces the issue's done checks; an empty list clears them.
	DoneChecks *[]issueDoneCheck `json:"done_checks,omitempty"`
}

func (in issueTextUpdate) validate() error {
	if in.Title == nil && in.Description == nil && in.DoneChecks == nil {
		return usageError("provide a title, description or done checks to update")
	}
	return in.validateRevision()
}

func (in issueTextUpdate) validateRevision() error {
	if in.Revision != nil && *in.Revision < 1 {
		return usageError("revision must be positive")
	}
	return nil
}

type issueAttachmentUpdate struct {
	issueTextUpdate
	DescriptionAttachmentIDs []string `json:"description_attachment_ids"`
}

// issueDescriptionState is what changing an issue's description attachments
// needs to know about the issue.
type issueDescriptionState struct {
	ID          uuid.UUID `json:"id"`
	Description string    `json:"description"`
	Revision    int32     `json:"revision"`
	Attachments []struct {
		ID uuid.UUID `json:"id"`
	} `json:"attachments"`
}

// addAttachments adds ids to the issue's description attachments, along with
// any text change. The server replaces the whole set and wants a revision.
func (issue issueDescriptionState) addAttachments(ctx context.Context, client *Client, ids []string, text issueTextUpdate) (json.RawMessage, error) {
	if issue.ID == uuid.Nil {
		return nil, errors.New("the API returned no issue ID")
	}
	update := issueAttachmentUpdate{issueTextUpdate: text, DescriptionAttachmentIDs: make([]string, 0, len(issue.Attachments)+len(ids))}
	if update.Revision == nil {
		update.Revision = &issue.Revision
	}
	for _, attachment := range issue.Attachments {
		update.DescriptionAttachmentIDs = append(update.DescriptionAttachmentIDs, attachment.ID.String())
	}
	for _, id := range ids {
		if !slices.Contains(update.DescriptionAttachmentIDs, id) {
			update.DescriptionAttachmentIDs = append(update.DescriptionAttachmentIDs, id)
		}
	}
	var updated json.RawMessage
	err := client.Do(ctx, http.MethodPatch, issuePath(issue.ID.String()), update, &updated)
	return updated, err
}

func issueUpdateCommand(deps Deps) *cobra.Command {
	var title string
	var revision int32
	var attachmentValues, doneChecks []string
	var clearDoneChecks bool
	cmd := &cobra.Command{
		Use:   "update <id|identifier> [--title <title>] [--description <text>|--description-file <path>|-] [--attachment <path|uuid>]...",
		Short: "Update the title, description or description attachments of an issue",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			description, err := readTextSource(cmd, "description", args[1:], false)
			if err != nil {
				return err
			}
			attachments, err := parseAttachmentArgs(attachmentValues)
			if err != nil {
				return err
			}
			input := issueTextUpdate{Description: description}
			if cmd.Flags().Changed("title") {
				input.Title = &title
			}
			if len(doneChecks) > 0 && clearDoneChecks {
				return usageError("choose --done-check or --clear-done-checks")
			}
			if len(doneChecks) > 0 || clearDoneChecks {
				checks, err := parseDoneCheckFlags(doneChecks)
				if err != nil {
					return err
				}
				input.DoneChecks = &checks
			}
			if cmd.Flags().Changed("revision") {
				input.Revision = &revision
			}
			validate := input.validate
			if len(attachments) > 0 {
				validate = input.validateRevision
			}
			if err := validate(); err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var current *issueDescriptionState
			load := func() (string, error) {
				if current == nil {
					var issue issueDescriptionState
					if err := client.Do(cmd.Context(), http.MethodGet, issuePath(args[0]), nil, &issue); err != nil {
						return "", err
					}
					current = &issue
				}
				return current.Description, nil
			}
			if len(attachments) > 0 {
				if _, err := load(); err != nil {
					return err
				}
			}
			if err := publishMarkdown(cmd.Context(), client, "description", description, attachments, load, attachLocalFilesHint); err != nil {
				return err
			}
			if len(attachments) == 0 {
				return requestIssue(cmd, client, http.MethodPatch, issuePath(args[0]), input)
			}
			issue, err := current.addAttachments(cmd.Context(), client, attachments.ids(), input)
			if err != nil {
				return err
			}
			return printResource(cmd, client, issue, issueTablePrinter(cmd, client, false))
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "New issue title")
	cmd.Flags().String("description", "", "New issue description (pass an empty string to clear)")
	cmd.Flags().String("description-file", "", "Read the description from a file")
	cmd.Flags().Int32Var(&revision, "revision", 0, "Only change issue text at this revision")
	cmd.Flags().StringArrayVar(&attachmentValues, "attachment", nil, "Add a local file or an uploaded attachment UUID to the description attachments; inline links naming the file point at the upload (repeatable)")
	cmd.Flags().StringArrayVar(&doneChecks, "done-check", nil, doneCheckFlagUsage+"; replaces the current list")
	cmd.Flags().BoolVar(&clearDoneChecks, "clear-done-checks", false, "Remove all done checks")
	return cmd
}

func issueStatusCommand(deps Deps) *cobra.Command {
	var summary, comment string
	cmd := &cobra.Command{
		Use:   "status <id|identifier> <status_key>",
		Short: "Change an issue's status",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			path := issuePath(args[0])
			input := map[string]string{"status_key": args[1]}
			if summary != "" {
				input["review_summary"] = summary
			}
			if comment != "" {
				input["review_comment_id"] = comment
			}
			if client.runAuthenticated() {
				return requestIssue(cmd, client, http.MethodPost, path+"/move", input)
			}
			if jsonOutput(cmd) {
				return requestIssue(cmd, client, http.MethodPatch, path, input)
			}
			var before, after issueRow
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &before); err != nil {
				return err
			}
			if err := client.Do(cmd.Context(), http.MethodPatch, path, input, &after); err != nil {
				return err
			}
			names := client.actorNames(cmd.Context())
			if err := printIssueTable(cmd, []issueRow{after}, names); err != nil {
				return err
			}
			if before.Assignee.label() != after.Assignee.label() {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "Assignee changed from %s to %s\n", tableText(names.label(before.Assignee)), tableText(names.label(after.Assignee)))
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&summary, "review-summary", "", "Delivery summary for a human review (personal login or Chief of Staff run only; other agent runs must post a comment and pass --review-comment)")
	cmd.Flags().StringVar(&comment, "review-comment", "", "Delivery comment UUID for a human review")
	return cmd
}

func issueAssignCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "assign <id|identifier> <me|none|member:<uuid>|agent:<uuid>|squad:<uuid>>",
		Short: "Change an issue's assignee",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			person, err := resolveAssignee(cmd, client, args[1])
			if err != nil {
				return err
			}
			return requestIssue(cmd, client, http.MethodPatch, issuePath(args[0]), map[string]*apiPerson{"assignee": person})
		},
	}
}

type ciReportRow struct {
	CommentID      string  `json:"comment_id"`
	TriggeredRunID *string `json:"triggered_run_id"`
	CIFixAttempt   int     `json:"ci_fix_attempt"`
	LimitReached   bool    `json:"limit_reached"`
	SameFailure    bool    `json:"same_failure"`
}

func (row ciReportRow) cells() []string {
	run := "none"
	if row.TriggeredRunID != nil && *row.TriggeredRunID != "" {
		run = *row.TriggeredRunID
	}
	return []string{row.CommentID, run, strconv.Itoa(row.CIFixAttempt), strconv.FormatBool(row.LimitReached), strconv.FormatBool(row.SameFailure)}
}

func issueCIReportCommand(deps Deps) *cobra.Command {
	var status, checkName, summary, prURL string
	cmd := &cobra.Command{
		Use:   "ci-report <id|identifier> --status <passed|failed>",
		Short: "Report CI check status for an issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if status != "passed" && status != "failed" {
				return usageError("--status must be passed or failed")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			if client.runAuthenticated() {
				return authError("ci-report requires a personal login")
			}
			input := map[string]any{"status": status}
			if cmd.Flags().Changed("check") {
				input["check_name"] = checkName
			}
			if cmd.Flags().Changed("summary") {
				input["summary"] = summary
			}
			if cmd.Flags().Changed("pr-url") {
				input["pr_url"] = prURL
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, issuePath(args[0])+"/ci-status", input, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[ciReportRow](cmd, []string{"COMMENT ID", "TRIGGERED RUN", "CI FIX ATTEMPT", "LIMIT REACHED", "SAME FAILURE"}))
		},
	}
	cmd.Flags().StringVar(&status, "status", "", "CI check status: passed or failed")
	cmd.Flags().StringVar(&checkName, "check", "", "CI check or job name")
	cmd.Flags().StringVar(&summary, "summary", "", "CI failure or status summary")
	cmd.Flags().StringVar(&prURL, "pr-url", "", "Pull request URL associated with this check")
	return cmd
}

func decodeCheckpointConfirmation(raw json.RawMessage, requestedContinue bool) (commentID string, cont bool, hop int, err error) {
	if len(raw) == 0 || raw[0] != '{' {
		return "", false, 0, errors.New("expected a JSON object from the API")
	}
	target := raw
	var envelope struct {
		Checkpoint json.RawMessage `json:"checkpoint"`
	}
	if uErr := json.Unmarshal(raw, &envelope); uErr == nil && len(envelope.Checkpoint) > 0 && envelope.Checkpoint[0] == '{' {
		target = envelope.Checkpoint
	}
	var fields struct {
		CommentID string `json:"comment_id"`
		Comment   *struct {
			ID string `json:"id"`
		} `json:"comment"`
		Continuation         *bool `json:"continuation"`
		Continued            *bool `json:"continued"`
		ContinuationEnqueued *bool `json:"continuation_enqueued"`
		Continue             *bool `json:"continue"`
		NextHop              *int  `json:"next_hop"`
		ContinuationHop      *int  `json:"continuation_hop"`
		Hop                  *int  `json:"hop"`
	}
	if uErr := json.Unmarshal(target, &fields); uErr != nil {
		return "", false, 0, errors.New("invalid checkpoint fields in the API response")
	}
	commentID = fields.CommentID
	if commentID == "" && fields.Comment != nil {
		commentID = fields.Comment.ID
	}
	if commentID == "" {
		commentID = "-"
	}
	cont = requestedContinue
	for _, candidate := range []*bool{fields.Continuation, fields.Continued, fields.ContinuationEnqueued, fields.Continue} {
		if candidate != nil {
			cont = *candidate
			break
		}
	}
	for _, candidate := range []*int{fields.NextHop, fields.ContinuationHop, fields.Hop} {
		if candidate != nil {
			hop = *candidate
			break
		}
	}
	return commentID, cont, hop, nil
}

func issueCheckpointCommand(deps Deps) *cobra.Command {
	var (
		cont         bool
		freshSession bool
		jsonFlag     bool
	)
	cmd := &cobra.Command{
		Use:   "checkpoint <id|identifier> (--body <text>|--body-file <path>|-)",
		Short: "Record a milestone checkpoint and optionally enqueue a continuation run",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimSpace(args[0])
			if ref == "" {
				return usageError("issue identifier or UUID is required")
			}
			body, err := readTextSource(cmd, "body", args[1:], true)
			if err != nil {
				return err
			}
			if strings.TrimSpace(*body) == "" {
				return usageError("body must not be empty")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			payload := map[string]any{
				"body":          *body,
				"continue":      cont,
				"fresh_session": freshSession,
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, issuePath(ref)+"/checkpoints", payload, &raw); err != nil {
				return err
			}
			if wantJSONOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			commentID, contOut, hopOut, err := decodeCheckpointConfirmation(raw, cont)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Checkpoint recorded (comment %s, continuation=%t, hop=%d)\n", tableText(commentID), contOut, hopOut)
			return err
		},
	}
	cmd.Flags().String("body", "", "Checkpoint summary body")
	cmd.Flags().String("body-file", "", "Read checkpoint summary from a file")
	cmd.Flags().BoolVar(&cont, "continue", true, "Enqueue a continuation run after this checkpoint")
	cmd.Flags().BoolVar(&freshSession, "fresh-session", true, "Start the continuation run in a fresh native session")
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Output raw JSON")
	return cmd
}

func requestIssue(cmd *cobra.Command, client *Client, method, path string, input any) error {
	var issue json.RawMessage
	if err := client.Do(cmd.Context(), method, path, input, &issue); err != nil {
		return err
	}
	return printResource(cmd, client, issue, issueTablePrinter(cmd, client, false))
}

func resolveAssignee(cmd *cobra.Command, client *Client, value string) (*apiPerson, error) {
	if value == "none" {
		return nil, nil
	}
	if value == "me" {
		if client.runAuthenticated() {
			return nil, authError("--assignee me requires a personal login")
		}
		me, err := client.me(cmd.Context())
		if err != nil {
			return nil, err
		}
		id, err := uuid.Parse(me.User.ID)
		if err != nil {
			return nil, errors.New("the API profile has no valid user ID")
		}
		return &apiPerson{Type: "member", ID: id.String()}, nil
	}
	if kind, candidate, ok := strings.Cut(value, ":"); ok {
		switch kind {
		case "member", "agent", "squad":
			if id, err := uuid.Parse(candidate); err == nil {
				return &apiPerson{Type: kind, ID: id.String()}, nil
			}
		}
	}
	return nil, usageError("assignee must be me, none, member:<uuid>, agent:<uuid>, or squad:<uuid>")
}

func resolveParent(cmd *cobra.Command, client *Client, ref string) (string, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return id.String(), nil
	}
	if ref == "" {
		return "", usageError("--parent requires an issue UUID or identifier")
	}
	var parent struct {
		ID uuid.UUID
	}
	if err := client.Do(cmd.Context(), http.MethodGet, issuePath(ref), nil, &parent); err != nil {
		return "", fmt.Errorf("resolve parent issue: %w", err)
	}
	if parent.ID == uuid.Nil {
		return "", errors.New("the API returned no parent issue ID")
	}
	return parent.ID.String(), nil
}

func readTextSource(cmd *cobra.Command, field string, args []string, required bool) (*string, error) {
	inline := cmd.Flags().Changed(field)
	file := cmd.Flags().Changed(field + "-file")
	stdin := len(args) == 1 && args[0] == "-"
	if len(args) > 0 && !stdin || inline && (file || stdin) || file && stdin {
		return nil, usageErrorf("choose one source for %s: --%s, --%s-file, or - for stdin", field, field, field)
	}
	if inline {
		return new(cmd.Flag(field).Value.String()), nil
	}

	var reader io.Reader
	source := field + " from stdin"
	switch {
	case file:
		return readTextFile(cmd.Flag(field+"-file").Value.String(), field+" file")
	case stdin:
		reader = cmd.InOrStdin()
	case required:
		return nil, usageErrorf("provide %s with --%s, --%s-file, or - for stdin", field, field, field)
	default:
		return nil, nil
	}

	return readTextReader(reader, source)
}

func readTextFile(path, source string) (*string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", source, err)
	}
	defer f.Close()
	return readTextReader(f, source)
}

func readTextReader(reader io.Reader, source string) (*string, error) {
	const limit = 1 << 20
	content, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", source, err)
	}
	if len(content) > limit {
		return nil, usageErrorf("%s exceeds the 1 MiB limit", source)
	}
	if !utf8.Valid(content) {
		return nil, usageErrorf("%s is not valid UTF-8", source)
	}
	return new(string(content)), nil
}
