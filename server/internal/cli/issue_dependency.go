package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

type issueDependencyRow struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	StatusKey  string `json:"status_key"`
	State      string `json:"state"`
	Title      string `json:"title"`
}

func (row issueDependencyRow) cells() []string {
	return []string{row.Identifier, row.StatusKey, row.State, row.Title}
}

type issueDependencies struct {
	WaitingOn []issueDependencyRow `json:"waiting_on"`
	Blocking  []issueDependencyRow `json:"blocking"`
}

func issueDependencyPath(issue string) string {
	return issuePath(issue) + "/dependencies"
}

func issueDependencyCommand(deps Deps) *cobra.Command {
	group := &cobra.Command{Use: "dependency", Short: "Manage issue prerequisites"}
	group.AddCommand(&cobra.Command{
		Use:   "list <issue>",
		Short: "List an issue's prerequisites and the issues it blocks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, issueDependencyPath(args[0]), nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, func(rows []issueDependencies) error {
				out := cmd.OutOrStdout()
				printRows := tablePrinter[issueDependencyRow](cmd, []string{"IDENTIFIER", "STATUS", "STATE", "TITLE"})
				if _, err := fmt.Fprintln(out, "Waiting on"); err != nil {
					return err
				}
				if err := printRows(rows[0].WaitingOn); err != nil {
					return err
				}
				if _, err := fmt.Fprint(out, "\nBlocking\n"); err != nil {
					return err
				}
				return printRows(rows[0].Blocking)
			})
		},
	})
	for _, action := range []struct{ name, help, method string }{
		{"add", "Add a prerequisite to an issue", http.MethodPost},
		{"remove", "Remove a prerequisite from an issue", http.MethodDelete},
	} {
		group.AddCommand(&cobra.Command{
			Use:   action.name + " <issue> <blocker>",
			Short: action.help,
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				client, err := workspaceClient(cmd, deps)
				if err != nil {
					return err
				}
				return changeIssueDependency(cmd.Context(), client, action.method, args[0], args[1])
			},
		})
	}
	return group
}

func changeIssueDependency(ctx context.Context, client *Client, method, issue, blocker string) error {
	path := issueDependencyPath(issue)
	if method == http.MethodPost {
		return client.Do(ctx, method, path, map[string]string{"blocker": blocker}, nil)
	}
	if strings.TrimSpace(blocker) == "" {
		return usageError("blocker is required")
	}
	id, err := resolveIssueRefUUID(ctx, client, blocker)
	if err != nil {
		return err
	}
	return client.Do(ctx, method, path+"/"+id, nil, nil)
}

func resolveIssueRefUUID(ctx context.Context, client *Client, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return id.String(), nil
	}
	var issue struct {
		ID uuid.UUID `json:"id"`
	}
	if err := client.Do(ctx, http.MethodGet, issuePath(ref), nil, &issue); err != nil {
		return "", err
	}
	if issue.ID == uuid.Nil {
		return "", errors.New("the API returned no issue ID")
	}
	return issue.ID.String(), nil
}

func getIssueWithDependencies(ctx context.Context, client *Client, ref string) (json.RawMessage, error) {
	var issue json.RawMessage
	if err := client.Do(ctx, http.MethodGet, issuePath(ref), nil, &issue); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(issue, &fields); err != nil {
		return nil, fmt.Errorf("decode issue: %w", err)
	}
	var waitingCount int
	if raw, ok := fields["waiting_count"]; ok {
		if err := json.Unmarshal(raw, &waitingCount); err != nil {
			return nil, fmt.Errorf("decode issue waiting_count: %w", err)
		}
	}
	if waitingCount == 0 {
		return issue, nil
	}

	var deps issueDependencies
	if err := client.Do(ctx, http.MethodGet, issueDependencyPath(ref), nil, &deps); err != nil {
		return nil, err
	}
	waiting := slices.DeleteFunc(deps.WaitingOn, func(row issueDependencyRow) bool {
		return row.State == "satisfied"
	})
	if len(waiting) > 0 {
		waitingJSON, err := json.Marshal(waiting)
		if err != nil {
			return nil, fmt.Errorf("encode unfinished issue dependencies: %w", err)
		}
		fields["waiting_on"] = waitingJSON
	}
	fields["waiting_count"] = json.RawMessage(strconv.Itoa(len(waiting)))
	hasCancelledBlocker := slices.ContainsFunc(waiting, func(row issueDependencyRow) bool {
		return row.State == "cancelled"
	})
	fields["has_cancelled_blocker"] = json.RawMessage(strconv.FormatBool(hasCancelledBlocker))
	return json.Marshal(fields)
}
