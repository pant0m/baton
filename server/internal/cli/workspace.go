package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type workspaceInfoRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	IssuePrefix string `json:"issue_prefix"`
	Role        string `json:"role"`
}

func (row workspaceInfoRow) cells() []string {
	return []string{row.ID, row.Slug, row.IssuePrefix, row.Role, row.Name}
}

type workspaceMemberRow struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Role   string `json:"role"`
}

func (row workspaceMemberRow) cells() []string {
	return []string{row.UserID, row.Name, row.Role}
}

type workspaceSearchItemRow struct {
	Kind            string  `json:"kind"`
	ID              string  `json:"id"`
	Title           string  `json:"title"`
	Subtitle        string  `json:"subtitle"`
	IssueIdentifier *string `json:"issue_identifier"`
}

func (row workspaceSearchItemRow) cells() []string {
	ref := row.ID
	if row.IssueIdentifier != nil && *row.IssueIdentifier != "" {
		ref = *row.IssueIdentifier
	}
	return []string{row.Kind, ref, row.Title, row.Subtitle}
}

func workspaceCommand(deps Deps) *cobra.Command {
	command := &cobra.Command{Use: "workspace", Short: "Manage your workspace selection and inspect workspace details"}
	getCmd := &cobra.Command{
		Use:   "get",
		Short: "Show the current workspace details and caller role",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/workspace", nil, &raw); err != nil {
				return err
			}
			return printResource(cmd, client, raw, tablePrinter[workspaceInfoRow](cmd, []string{"ID", "SLUG", "PREFIX", "ROLE", "NAME"}))
		},
	}
	addOutputFlag(getCmd)
	command.AddCommand(getCmd, &cobra.Command{
		Use:   "list",
		Short: "List your workspaces",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			me, cfg, err := authenticatedProfile(cmd, deps)
			if err != nil {
				return err
			}
			for _, workspace := range me.Workspaces {
				marker := " "
				if workspace.ID == cfg.WorkspaceID {
					marker = "*"
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s\t%s\n", marker, tableText(workspace.Slug), tableText(workspace.Name)); err != nil {
					return err
				}
			}
			return nil
		},
	}, &cobra.Command{
		Use:   "use <slug>",
		Short: "Select a workspace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			me, cfg, err := authenticatedProfile(cmd, deps)
			if err != nil {
				return err
			}
			slugs := make([]string, 0, len(me.Workspaces))
			for _, workspace := range me.Workspaces {
				if workspace.Slug == args[0] {
					latest, err := loadConfig()
					if err != nil {
						return err
					}
					if latest.ServerURL != cfg.ServerURL || latest.Token != cfg.Token {
						return errors.New("login configuration changed. Retry workspace selection")
					}
					latest.WorkspaceID = workspace.ID
					if err := saveConfig(latest); err != nil {
						return err
					}
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "Selected workspace %s\n", tableText(workspace.Name))
					return err
				}
				slugs = append(slugs, terminalText(workspace.Slug))
			}
			if len(slugs) == 0 {
				return notFoundErrorf("no workspaces available")
			}
			return notFoundErrorf("unknown workspace. Available slugs: %s", redactTokens(strings.Join(slugs, ", ")))
		},
	})
	return command
}

func memberCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "member", Short: "Inspect workspace members"}
	addOutputFlag(cmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List workspace members",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var res struct {
				Members json.RawMessage `json:"members"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/members", nil, &res); err != nil {
				return err
			}
			return printCollection(cmd, client, res.Members, tablePrinter[workspaceMemberRow](cmd, []string{"USER_ID", "NAME", "ROLE"}))
		},
	})
	return cmd
}

func searchCommand(deps Deps) *cobra.Command {
	var category string
	var limit int
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search workspace issues, comments, docs, chats, and projects",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.TrimSpace(args[0])
			if query == "" {
				return usageError("query is required")
			}
			q := url.Values{}
			q.Set("q", query)
			if strings.TrimSpace(category) != "" {
				q.Set("category", strings.TrimSpace(category))
			}
			if cmd.Flags().Changed("limit") {
				if limit < 1 || limit > 100 {
					return usageError("--limit must be between 1 and 100")
				}
				q.Set("limit", strconv.Itoa(limit))
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/search?"+q.Encode(), nil, &raw); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				return printJSON(cmd, client, raw)
			}
			var env struct {
				Results json.RawMessage `json:"results"`
			}
			if err := json.Unmarshal(raw, &env); err != nil {
				return err
			}
			return printCollection(cmd, client, env.Results, tablePrinter[workspaceSearchItemRow](cmd, []string{"KIND", "REF", "TITLE", "SUBTITLE"}))
		},
	}
	addOutputFlag(cmd)
	cmd.Flags().StringVar(&category, "category", "", "Result category: all, issue, comment, doc, chat, or project")
	cmd.Flags().IntVar(&limit, "limit", 0, "Maximum results to return (1 to 100)")
	return cmd
}
