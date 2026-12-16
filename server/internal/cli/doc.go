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

const docsPath = "/api/docs"

var docColumns = []string{"ID", "REV", "TITLE", "PROJECT", "PARENT", "FOLDER"}

type docRow struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Content    string  `json:"content"`
	Icon       string  `json:"icon"`
	Visibility string  `json:"visibility"`
	Revision   int32   `json:"revision"`
	ProjectID  *string `json:"project_id"`
	ParentID   *string `json:"parent_id"`
	FolderID   *string `json:"folder_id"`
}

func (row docRow) cells() []string {
	proj := "-"
	if row.ProjectID != nil && *row.ProjectID != "" {
		proj = *row.ProjectID
	}
	parent := "-"
	if row.ParentID != nil && *row.ParentID != "" {
		parent = *row.ParentID
	}
	folder := "-"
	if row.FolderID != nil && *row.FolderID != "" {
		folder = *row.FolderID
	}
	return []string{row.ID, strconv.Itoa(int(row.Revision)), row.Title, proj, parent, folder}
}

func docPath(id string) string {
	return docsPath + "/" + url.PathEscape(strings.TrimSpace(id))
}

func docCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doc",
		Short: "Manage workspace documents",
	}
	addOutputFlag(cmd)
	comments := &cobra.Command{Use: "comment", Short: "Read and reply to discussions"}
	comments.AddCommand(docOperationCommand(deps, "comment_list", "list <id>", "Read document comments"), docOperationCommand(deps, "comment_add", "add <id>", "Post a document comment"))
	cmd.AddCommand(comments, docOperationCommand(deps, "edit", "edit <id>", "Replace a quoted passage"), docOperationCommand(deps, "history", "history <id>", "Read document history"), docOperationCommand(deps, "search", "search <query>", "Search document titles and content"))
	cmd.AddCommand(
		docListCommand(deps),
		docGetCommand(deps),
		docCreateCommand(deps),
		docUpdateCommand(deps),
		docVisibilityCommand(deps),
		docMoveCommand(deps),
		docRestoreCommand(deps),
		docFolderCommand(deps),
	)
	return cmd
}

func docListCommand(deps Deps) *cobra.Command {
	var projectID, folderID string
	var includeArchived bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workspace documents",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			query := url.Values{}
			if trimmed := strings.TrimSpace(projectID); trimmed != "" {
				if trimmed != "none" {
					if _, parseErr := uuid.Parse(trimmed); parseErr != nil {
						return usageError("--project-id must be a UUID or none")
					}
				}
				query.Set("project_id", trimmed)
			}
			if trimmed := strings.TrimSpace(folderID); trimmed != "" {
				if trimmed != "none" {
					if _, parseErr := uuid.Parse(trimmed); parseErr != nil {
						return usageError("--folder-id must be a UUID or none")
					}
				}
				query.Set("folder_id", trimmed)
			}
			if includeArchived {
				query.Set("include_archived", "true")
			}
			path := docsPath
			if encoded := query.Encode(); encoded != "" {
				path += "?" + encoded
			}
			var result struct {
				Docs json.RawMessage `json:"docs"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &result); err != nil {
				return err
			}
			return printCollection(cmd, client, result.Docs, tablePrinter[docRow](cmd, docColumns))
		},
	}
	cmd.Flags().StringVar(&projectID, "project-id", "", "Filter by project UUID or none")
	cmd.Flags().StringVar(&folderID, "folder-id", "", "Filter by folder UUID or none")
	cmd.Flags().BoolVar(&includeArchived, "include-archived", false, "Include archived documents")
	return cmd
}

func printDocResource(cmd *cobra.Command, client *Client, payload json.RawMessage, showContent bool) error {
	return printResource(cmd, client, payload, func(rows []docRow) error {
		if err := printTable(cmd, docColumns, rows, func(row docRow) []string { return row.cells() }); err != nil {
			return err
		}
		if showContent && rows[0].Content != "" {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "\n%s\n", redactTokens(rows[0].Content))
			return err
		}
		return nil
	})
}

func docGetCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Read a workspace document",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("document id must be a valid UUID")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodGet, docPath(id.String()), nil, &raw); err != nil {
				return err
			}
			return printDocResource(cmd, client, raw, true)
		},
	}
}

func docCreateCommand(deps Deps) *cobra.Command {
	var title, icon, parentID, folderID, projectID string
	var private bool
	cmd := &cobra.Command{
		Use:   "create --title <title> [--private] [--content <text>|--content-file <path>|-]",
		Short: "Create a workspace or private document",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(title) == "" {
				return usageError("--title is required")
			}
			if private && (strings.TrimSpace(parentID) != "" || strings.TrimSpace(folderID) != "" || strings.TrimSpace(projectID) != "") {
				return usageError("--private cannot be combined with --parent-id, --folder-id, or --project-id")
			}
			content, err := readTextSource(cmd, "content", args, false)
			if err != nil {
				return err
			}
			payload := map[string]any{
				"title": title,
			}
			if content != nil {
				payload["content"] = *content
			}
			if cmd.Flags().Changed("icon") {
				payload["icon"] = icon
			}
			if trimmed := strings.TrimSpace(parentID); trimmed != "" {
				parsed, parseErr := uuid.Parse(trimmed)
				if parseErr != nil || parsed == uuid.Nil {
					return usageError("--parent-id must be a valid UUID")
				}
				payload["parent_id"] = parsed.String()
			}
			if trimmed := strings.TrimSpace(folderID); trimmed != "" {
				parsed, parseErr := uuid.Parse(trimmed)
				if parseErr != nil || parsed == uuid.Nil {
					return usageError("--folder-id must be a valid UUID")
				}
				payload["folder_id"] = parsed.String()
			}
			if trimmed := strings.TrimSpace(projectID); trimmed != "" {
				parsed, parseErr := uuid.Parse(trimmed)
				if parseErr != nil || parsed == uuid.Nil {
					return usageError("--project-id must be a valid UUID")
				}
				payload["project_id"] = parsed.String()
			}

			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			if err := publishMarkdown(cmd.Context(), client, "document", content, nil, nil, uploadLocalFilesHint); err != nil {
				return err
			}
			endpoint := docsPath
			if private {
				endpoint = docsPath + "/private"
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, endpoint, payload, &raw); err != nil {
				return err
			}
			return printDocResource(cmd, client, raw, false)
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Document title")
	cmd.Flags().String("content", "", "Markdown content")
	cmd.Flags().String("content-file", "", "Read Markdown content from a file")
	cmd.Flags().StringVar(&icon, "icon", "", "Optional document icon")
	cmd.Flags().StringVar(&parentID, "parent-id", "", "Optional parent document UUID")
	cmd.Flags().StringVar(&folderID, "folder-id", "", "Optional folder UUID")
	cmd.Flags().StringVar(&projectID, "project-id", "", "Optional project UUID")
	cmd.Flags().BoolVar(&private, "private", false, "Create a private document visible only to you")
	return cmd
}

func docVisibilityCommand(deps Deps) *cobra.Command {
	var visibility, projectID, folderID string
	var expectedRevision int
	cmd := &cobra.Command{
		Use:   "visibility <id> --visibility <workspace|private> --expected-revision <n>",
		Short: "Publish a private document to the workspace or make an owned document private",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("document id must be a valid UUID")
			}
			vis := strings.TrimSpace(visibility)
			if vis != "workspace" && vis != "private" {
				return usageError("--visibility must be workspace or private")
			}
			revisionSet := cmd.Flags().Changed("expected-revision") || cmd.Flags().Changed("revision")
			if !revisionSet || expectedRevision < 1 {
				return usageError("--expected-revision must be a positive integer")
			}
			if vis == "private" && (strings.TrimSpace(projectID) != "" || strings.TrimSpace(folderID) != "") {
				return usageError("--project-id and --folder-id cannot be used with --visibility private")
			}
			payload := map[string]any{
				"visibility":        vis,
				"expected_revision": expectedRevision,
			}
			if trimmed := strings.TrimSpace(projectID); trimmed != "" {
				parsed, parseErr := uuid.Parse(trimmed)
				if parseErr != nil || parsed == uuid.Nil {
					return usageError("--project-id must be a valid UUID")
				}
				payload["project_id"] = parsed.String()
			}
			if trimmed := strings.TrimSpace(folderID); trimmed != "" {
				parsed, parseErr := uuid.Parse(trimmed)
				if parseErr != nil || parsed == uuid.Nil {
					return usageError("--folder-id must be a valid UUID")
				}
				payload["folder_id"] = parsed.String()
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, docPath(id.String())+"/visibility", payload, &raw); err != nil {
				return err
			}
			return printDocResource(cmd, client, raw, false)
		},
	}
	cmd.Flags().StringVar(&visibility, "visibility", "", "Target visibility: workspace or private")
	cmd.Flags().IntVar(&expectedRevision, "expected-revision", 0, "Expected current revision number")
	cmd.Flags().IntVar(&expectedRevision, "revision", 0, "Alias for --expected-revision")
	_ = cmd.Flags().MarkHidden("revision")
	cmd.Flags().StringVar(&projectID, "project-id", "", "Optional project UUID when publishing to workspace")
	cmd.Flags().StringVar(&folderID, "folder-id", "", "Optional folder UUID when publishing to workspace")
	return cmd
}

func docUpdateCommand(deps Deps) *cobra.Command {
	var expectedRevision int
	var title, icon, projectID, summary string
	var archived bool
	cmd := &cobra.Command{
		Use:   "update <id> --expected-revision <n> [--title <title>] [--content <text>|--content-file <path>|-] [--summary <text>]",
		Short: "Update a workspace document with optimistic concurrency",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("document id must be a valid UUID")
			}
			revisionSet := cmd.Flags().Changed("expected-revision") || cmd.Flags().Changed("revision")
			if !revisionSet || expectedRevision < 1 {
				return usageError("--expected-revision must be a positive integer")
			}
			content, err := readDocumentWriteSource(cmd, "content", args[1:], false)
			if err != nil {
				return err
			}
			payload := map[string]any{
				"expected_revision": expectedRevision,
			}
			changed := false
			if cmd.Flags().Changed("title") {
				payload["title"] = title
				changed = true
			}
			if content != nil {
				payload["content"] = *content
				changed = true
			}
			if cmd.Flags().Changed("icon") {
				payload["icon"] = icon
				changed = true
			}
			if cmd.Flags().Changed("project-id") {
				trimmed := strings.TrimSpace(projectID)
				if trimmed == "" || trimmed == "none" {
					payload["project_id"] = nil
				} else {
					parsed, parseErr := uuid.Parse(trimmed)
					if parseErr != nil || parsed == uuid.Nil {
						return usageError("--project-id must be a valid UUID or none")
					}
					payload["project_id"] = parsed.String()
				}
				changed = true
			}
			if cmd.Flags().Changed("summary") {
				payload["summary"] = summary
			}
			if cmd.Flags().Changed("archived") {
				payload["archived"] = archived
				changed = true
			}
			if !changed {
				return usageError("provide at least one field to update (--title, --content, --content-file, -, --icon, --project-id, or --archived)")
			}

			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			current := func() (string, error) {
				var doc docRow
				err := client.Do(cmd.Context(), http.MethodGet, docPath(id.String()), nil, &doc)
				return doc.Content, err
			}
			if err := publishMarkdown(cmd.Context(), client, "document", content, nil, current, uploadLocalFilesHint); err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPatch, docPath(id.String()), payload, &raw); err != nil {
				return err
			}
			return printDocResource(cmd, client, raw, false)
		},
	}
	cmd.Flags().IntVar(&expectedRevision, "expected-revision", 0, "Expected current document revision (required)")
	cmd.Flags().StringVar(&title, "title", "", "Updated document title")
	cmd.Flags().String("content", "", "Updated Markdown content")
	cmd.Flags().String("content-file", "", "Read updated Markdown content from a file")
	cmd.Flags().StringVar(&icon, "icon", "", "Updated document icon")
	cmd.Flags().StringVar(&projectID, "project-id", "", "Updated project UUID or none")
	cmd.Flags().StringVar(&summary, "summary", "", "Revision change summary")
	cmd.Flags().BoolVar(&archived, "archived", false, "Archive or unarchive the document")
	return cmd
}

func readDocumentWriteSource(cmd *cobra.Command, field string, args []string, required bool) (*string, error) {
	value, err := readTextSource(cmd, field, args, required)
	// Shell arguments preserve a typed backslash-n. File, stdin and MCP inputs
	// preserve literal Markdown without guessing which escapes the writer meant.
	if err == nil && value != nil && cmd.Flags().Changed(field) && hasRunTokenContext() && strings.Contains(*value, `\n`) {
		return nil, usageErrorf("use actual line breaks or --%s-file for multiline Markdown or literal backslash-n", field)
	}
	return value, err
}
