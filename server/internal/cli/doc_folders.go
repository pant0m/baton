package cli

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const docFoldersPath = "/api/doc-folders"

var docFolderColumns = []string{"ID", "NAME", "PARENT", "POSITION"}

type docFolderRow struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	ParentID *string `json:"parent_id"`
	Position float64 `json:"position"`
}

func (row docFolderRow) cells() []string {
	parent := "-"
	if row.ParentID != nil && *row.ParentID != "" {
		parent = *row.ParentID
	}
	return []string{row.ID, row.Name, parent, strconv.FormatFloat(row.Position, 'f', -1, 64)}
}

func docFolderPath(id string) string {
	return docFoldersPath + "/" + url.PathEscape(strings.TrimSpace(id))
}

func printDocFolderResource(cmd *cobra.Command, client *Client, payload json.RawMessage) error {
	return printResource(cmd, client, payload, tablePrinter[docFolderRow](cmd, docFolderColumns))
}

func docMoveCommand(deps Deps) *cobra.Command {
	var folderID, parentID string
	var toRoot bool
	var position float64
	cmd := &cobra.Command{
		Use:   "move <id> [--folder <id>|--parent <id>|--root] [--position <n>]",
		Short: "Move a workspace document to a folder, parent document, or root",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("document id must be a valid UUID")
			}
			folderSet := strings.TrimSpace(folderID) != ""
			parentSet := strings.TrimSpace(parentID) != ""
			targets := 0
			if folderSet {
				targets++
			}
			if parentSet {
				targets++
			}
			if toRoot {
				targets++
			}
			if targets == 0 {
				return usageError("specify one of --folder, --parent, or --root")
			}
			if targets > 1 {
				return usageError("--folder, --parent, and --root are mutually exclusive")
			}

			payload := map[string]any{
				"parent_id": nil,
				"folder_id": nil,
			}
			if folderSet {
				parsed, parseErr := uuid.Parse(strings.TrimSpace(folderID))
				if parseErr != nil || parsed == uuid.Nil {
					return usageError("--folder must be a valid UUID")
				}
				payload["folder_id"] = parsed.String()
			}
			if parentSet {
				parsed, parseErr := uuid.Parse(strings.TrimSpace(parentID))
				if parseErr != nil || parsed == uuid.Nil {
					return usageError("--parent must be a valid UUID")
				}
				payload["parent_id"] = parsed.String()
			}
			if cmd.Flags().Changed("position") {
				if math.IsNaN(position) || math.IsInf(position, 0) {
					return usageError("--position must be finite")
				}
				payload["position"] = position
			}

			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, docPath(id.String())+"/move", payload, &raw); err != nil {
				return err
			}
			return printDocResource(cmd, client, raw, false)
		},
	}
	cmd.Flags().StringVar(&folderID, "folder", "", "Destination folder UUID")
	cmd.Flags().StringVar(&parentID, "parent", "", "Destination parent document UUID")
	cmd.Flags().BoolVar(&toRoot, "root", false, "Move document to the workspace root")
	cmd.Flags().Float64Var(&position, "position", 0, "Optional sort position")
	return cmd
}

func docRestoreCommand(deps Deps) *cobra.Command {
	var revision, expectedRevision int
	cmd := &cobra.Command{
		Use:     "restore <id> --revision <n> [--expected-revision <n>]",
		Aliases: []string{"rollback"},
		Short:   "Restore a workspace document to an earlier revision",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("document id must be a valid UUID")
			}
			if !cmd.Flags().Changed("revision") || revision < 1 {
				return usageError("--revision must be a positive integer")
			}
			if cmd.Flags().Changed("expected-revision") && expectedRevision < 1 {
				return usageError("--expected-revision must be a positive integer")
			}

			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			expRev := expectedRevision
			if !cmd.Flags().Changed("expected-revision") {
				var current docRow
				if err := client.Do(cmd.Context(), http.MethodGet, docPath(id.String()), nil, &current); err != nil {
					return err
				}
				expRev = int(current.Revision)
			}
			payload := map[string]any{
				"target_revision":   revision,
				"expected_revision": expRev,
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, docPath(id.String())+"/rollback", payload, &raw); err != nil {
				return err
			}
			return printDocResource(cmd, client, raw, false)
		},
	}
	cmd.Flags().IntVar(&revision, "revision", 0, "Target revision number to restore (required)")
	cmd.Flags().IntVar(&expectedRevision, "expected-revision", 0, "Optional expected current revision (defaults to current revision)")
	return cmd
}

func docFolderCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "folder",
		Short: "Manage knowledge base document folders",
	}
	cmd.AddCommand(
		docFolderListCommand(deps),
		docFolderCreateCommand(deps),
		docFolderUpdateCommand(deps),
		docFolderMoveCommand(deps),
	)
	return cmd
}

func docFolderListCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List workspace document folders",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Folders json.RawMessage `json:"folders"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, docFoldersPath, nil, &result); err != nil {
				return err
			}
			return printCollection(cmd, client, result.Folders, tablePrinter[docFolderRow](cmd, docFolderColumns))
		},
	}
}

func docFolderCreateCommand(deps Deps) *cobra.Command {
	var name, parentID string
	var position float64
	cmd := &cobra.Command{
		Use:   "create --name <name> [--parent <id>] [--position <n>]",
		Short: "Create a workspace document folder",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return usageError("--name is required")
			}
			payload := map[string]any{
				"name": name,
			}
			if trimmed := strings.TrimSpace(parentID); trimmed != "" {
				parsed, parseErr := uuid.Parse(trimmed)
				if parseErr != nil || parsed == uuid.Nil {
					return usageError("--parent must be a valid UUID")
				}
				payload["parent_id"] = parsed.String()
			}
			if cmd.Flags().Changed("position") {
				if math.IsNaN(position) || math.IsInf(position, 0) {
					return usageError("--position must be finite")
				}
				payload["position"] = position
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, docFoldersPath, payload, &raw); err != nil {
				return err
			}
			return printDocFolderResource(cmd, client, raw)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Folder name (required)")
	cmd.Flags().StringVar(&parentID, "parent", "", "Optional parent folder UUID")
	cmd.Flags().Float64Var(&position, "position", 0, "Optional sort position")
	return cmd
}

func docFolderUpdateCommand(deps Deps) *cobra.Command {
	var name string
	var position float64
	cmd := &cobra.Command{
		Use:   "update <id> [--name <name>] [--position <n>]",
		Short: "Rename or reposition a workspace document folder",
		Args:  cobra.ExactArgs(1),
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
				if math.IsNaN(position) || math.IsInf(position, 0) {
					return usageError("--position must be finite")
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
			if err := client.Do(cmd.Context(), http.MethodPatch, docFolderPath(id.String()), payload, &raw); err != nil {
				return err
			}
			return printDocFolderResource(cmd, client, raw)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Updated folder name")
	cmd.Flags().Float64Var(&position, "position", 0, "Updated sort position")
	return cmd
}

func docFolderMoveCommand(deps Deps) *cobra.Command {
	var parentID string
	var toRoot bool
	var position float64
	cmd := &cobra.Command{
		Use:   "move <id> [--parent <id>|--root] [--position <n>]",
		Short: "Move a workspace document folder to another folder or root",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(strings.TrimSpace(args[0]))
			if err != nil || id == uuid.Nil {
				return usageError("folder id must be a valid UUID")
			}
			parentSet := strings.TrimSpace(parentID) != ""
			if !parentSet && !toRoot {
				return usageError("specify either --parent or --root")
			}
			if parentSet && toRoot {
				return usageError("--parent and --root are mutually exclusive")
			}
			payload := map[string]any{
				"parent_id": nil,
			}
			if parentSet {
				parsed, parseErr := uuid.Parse(strings.TrimSpace(parentID))
				if parseErr != nil || parsed == uuid.Nil {
					return usageError("--parent must be a valid UUID")
				}
				payload["parent_id"] = parsed.String()
			}
			if cmd.Flags().Changed("position") {
				if math.IsNaN(position) || math.IsInf(position, 0) {
					return usageError("--position must be finite")
				}
				payload["position"] = position
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPost, docFolderPath(id.String())+"/move", payload, &raw); err != nil {
				return err
			}
			return printDocFolderResource(cmd, client, raw)
		},
	}
	cmd.Flags().StringVar(&parentID, "parent", "", "Destination parent folder UUID")
	cmd.Flags().BoolVar(&toRoot, "root", false, "Move folder to the workspace root")
	cmd.Flags().Float64Var(&position, "position", 0, "Optional sort position")
	return cmd
}
