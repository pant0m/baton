package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const issuesPath = "/api/issues"

var issueColumns = []string{"IDENTIFIER", "STATUS", "PRIORITY", "ASSIGNEE", "TITLE"}

type issueRow struct {
	Identifier string
	StatusKey  string `json:"status_key"`
	Priority   string
	Assignee   *apiPerson
	Title      string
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

func (issue issueRow) cells() []string {
	return []string{issue.Identifier, issue.StatusKey, issue.Priority, issue.Assignee.label(), issue.Title}
}

func issuePath(ref string) string {
	return issuesPath + "/" + url.PathEscape(ref)
}

func issueCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "issue", Short: "Manage issues"}
	cmd.AddCommand(issueListCommand(), issueCreateCommand(), issueStatusCommand(), issueAssignCommand(), commentCommand(), &cobra.Command{
		Use:   "get <id|identifier>",
		Short: "Show an issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient()
			if err != nil {
				return err
			}
			return requestIssue(cmd, client, http.MethodGet, issuePath(args[0]), nil)
		},
	})
	return cmd
}

func issueListCommand() *cobra.Command {
	var statuses []string
	var project, assignee string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workspace issues",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 || limit > 200 {
				return errors.New("--limit must be 1 to 200")
			}
			client, err := workspaceClient()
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
			if err := printCollection[issueRow](cmd, result.Issues, issueColumns); err != nil {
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
	cmd.Flags().StringVar(&assignee, "assignee", "", "Filter by assignee (me, none, or member:<uuid>)")
	cmd.Flags().IntVar(&limit, "limit", 50, "Maximum issues to return (1 to 200)")
	return cmd
}

func issueCreateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create --title <title> [--description <text>|--description-file <path>|-]",
		Short: "Create an issue",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			description, err := readTextSource(cmd, "description", args, false)
			if err != nil {
				return err
			}
			client, err := workspaceClient()
			if err != nil {
				return err
			}

			input := map[string]any{"title": cmd.Flag("title").Value.String()}
			if description != nil {
				input["description"] = *description
			}
			for flag, field := range map[string]string{"status": "status_key", "priority": "priority", "project": "project_id"} {
				if cmd.Flags().Changed(flag) {
					input[field] = cmd.Flag(flag).Value.String()
				}
			}
			if input["project_id"] == "none" {
				input["project_id"] = nil
			}
			if cmd.Flags().Changed("assignee") {
				input["assignee"], err = resolveAssignee(cmd, client, cmd.Flag("assignee").Value.String())
				if err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("parent") {
				input["parent_id"], err = resolveParent(cmd, client, cmd.Flag("parent").Value.String())
				if err != nil {
					return err
				}
			}
			return requestIssue(cmd, client, http.MethodPost, issuesPath, input)
		},
	}
	cmd.Flags().String("title", "", "Issue title")
	_ = cmd.MarkFlagRequired("title")
	cmd.Flags().String("description", "", "Issue description")
	cmd.Flags().String("description-file", "", "Read the description from a file")
	cmd.Flags().String("project", "", "Project UUID or none")
	cmd.Flags().String("status", "", "Initial status key")
	cmd.Flags().String("priority", "", "Issue priority")
	cmd.Flags().String("parent", "", "Parent issue UUID or identifier")
	cmd.Flags().String("assignee", "", "Set the assignee (me, none, or member:<uuid>)")
	return cmd
}

func issueStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status <id|identifier> <status_key>",
		Short: "Change an issue's status",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient()
			if err != nil {
				return err
			}
			path := issuePath(args[0])
			input := map[string]string{"status_key": args[1]}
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
			if err := printTable(cmd, issueColumns, []issueRow{after}); err != nil {
				return err
			}
			if old, current := before.Assignee.label(), after.Assignee.label(); old != current {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "Assignee changed from %s to %s\n", terminalText(old), terminalText(current))
				return err
			}
			return nil
		},
	}
}

func issueAssignCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "assign <id|identifier> <me|none|member:uuid>",
		Short: "Change an issue's assignee",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient()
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

func requestIssue(cmd *cobra.Command, client *Client, method, path string, input any) error {
	var issue json.RawMessage
	if err := client.Do(cmd.Context(), method, path, input, &issue); err != nil {
		return err
	}
	return printResource[issueRow](cmd, issue, issueColumns)
}

func resolveAssignee(cmd *cobra.Command, client *Client, value string) (*apiPerson, error) {
	if value == "none" {
		return nil, nil
	}
	if value == "me" {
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
	if candidate, ok := strings.CutPrefix(value, "member:"); ok {
		if id, err := uuid.Parse(candidate); err == nil {
			return &apiPerson{Type: "member", ID: id.String()}, nil
		}
	}
	return nil, errors.New("assignee must be me, none, or member:<uuid>")
}

func resolveParent(cmd *cobra.Command, client *Client, ref string) (string, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return id.String(), nil
	}
	if ref == "" {
		return "", errors.New("--parent requires an issue UUID or identifier")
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
		return nil, fmt.Errorf("choose one source for %s: --%s, --%s-file, or - for stdin", field, field, field)
	}
	switch {
	case inline:
		return new(cmd.Flag(field).Value.String()), nil
	case file:
		content, err := os.ReadFile(cmd.Flag(field + "-file").Value.String())
		if err != nil {
			return nil, fmt.Errorf("read %s file: %w", field, err)
		}
		return new(string(content)), nil
	case stdin:
		content, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, fmt.Errorf("read %s from stdin: %w", field, err)
		}
		return new(string(content)), nil
	case required:
		return nil, fmt.Errorf("provide %s with --%s, --%s-file, or - for stdin", field, field, field)
	default:
		return nil, nil
	}
}
