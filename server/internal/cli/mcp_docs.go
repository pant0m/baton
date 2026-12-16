package cli

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

func docExtraMCPTools() []mcpToolDefinition {
	return []mcpToolDefinition{
		{
			Name:        "baton_doc_list",
			Description: "List workspace documents with optional project, folder, or archived filters.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id":       map[string]any{"type": "string", "description": "Optional project UUID or 'none'."},
					"folder_id":        map[string]any{"type": "string", "description": "Optional folder UUID or 'none'."},
					"include_archived": map[string]any{"type": "boolean", "description": "Include archived documents."},
					"workspace":        map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_create",
			Description: "Create a new workspace document, optionally inside a folder or under a parent document.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"title"},
				"properties": map[string]any{
					"title":      map[string]any{"type": "string", "description": "Document title."},
					"content":    map[string]any{"type": "string", "description": "Markdown content."},
					"icon":       map[string]any{"type": "string", "description": "Document icon."},
					"folder_id":  map[string]any{"type": "string", "description": "Optional folder UUID."},
					"parent_id":  map[string]any{"type": "string", "description": "Optional parent document UUID."},
					"project_id": map[string]any{"type": "string", "description": "Optional project UUID."},
					"private":    map[string]any{"type": "boolean", "description": "Set true to create a private document visible only to the signed-in member."},
					"workspace":  map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_move",
			Description: "Move a document into a folder, under a parent document, or to the workspace root.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"doc_id"},
				"properties": map[string]any{
					"doc_id":    map[string]any{"type": "string", "format": "uuid", "description": "Document UUID."},
					"folder_id": map[string]any{"type": "string", "description": "Destination folder UUID."},
					"parent_id": map[string]any{"type": "string", "description": "Destination parent document UUID."},
					"root":      map[string]any{"type": "boolean", "description": "Set true to move the document to the workspace root."},
					"position":  map[string]any{"type": "number", "description": "Optional sort position."},
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_restore",
			Description: "Restore a document to an earlier revision.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"doc_id", "revision"},
				"properties": map[string]any{
					"doc_id":            map[string]any{"type": "string", "format": "uuid", "description": "Document UUID."},
					"revision":          map[string]any{"type": "integer", "minimum": 1, "description": "Target revision number to restore."},
					"expected_revision": map[string]any{"type": "integer", "minimum": 1, "description": "Optional expected current revision (defaults to current revision)."},
					"workspace":         map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_folder_list",
			Description: "List knowledge base document folders in the workspace.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_folder_create",
			Description: "Create a new knowledge base document folder.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name"},
				"properties": map[string]any{
					"name":      map[string]any{"type": "string", "description": "Folder name."},
					"parent_id": map[string]any{"type": "string", "description": "Optional parent folder UUID."},
					"position":  map[string]any{"type": "number", "description": "Optional sort position."},
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_folder_update",
			Description: "Rename or reposition a knowledge base document folder.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"folder_id"},
				"properties": map[string]any{
					"folder_id": map[string]any{"type": "string", "description": "Folder UUID."},
					"name":      map[string]any{"type": "string", "description": "New folder name."},
					"position":  map[string]any{"type": "number", "description": "Optional sort position."},
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_doc_folder_move",
			Description: "Move a knowledge base document folder under another folder or to the root.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"folder_id"},
				"properties": map[string]any{
					"folder_id": map[string]any{"type": "string", "description": "Folder UUID."},
					"parent_id": map[string]any{"type": "string", "description": "Destination parent folder UUID."},
					"root":      map[string]any{"type": "boolean", "description": "Set true to move the folder to the workspace root."},
					"position":  map[string]any{"type": "number", "description": "Optional sort position."},
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
	}
}

func isDocExtraMCPTool(name string) bool {
	switch name {
	case "baton_doc_list", "baton_doc_create", "baton_doc_move", "baton_doc_restore",
		"baton_doc_folder_list", "baton_doc_folder_create", "baton_doc_folder_update", "baton_doc_folder_move":
		return true
	default:
		return false
	}
}

func (s *mcpStdioServer) callExtraDocTool(ctx context.Context, name string, raw json.RawMessage) (mcpCallToolResult, bool) {
	switch name {
	case "baton_doc_list":
		return s.callDocList(ctx, raw), true
	case "baton_doc_create":
		return s.callDocCreate(ctx, raw), true
	case "baton_doc_move":
		return s.callDocMove(ctx, raw), true
	case "baton_doc_restore":
		return s.callDocRestore(ctx, raw), true
	case "baton_doc_folder_list":
		return s.callDocFolderList(ctx, raw), true
	case "baton_doc_folder_create":
		return s.callDocFolderCreate(ctx, raw), true
	case "baton_doc_folder_update":
		return s.callDocFolderUpdate(ctx, raw), true
	case "baton_doc_folder_move":
		return s.callDocFolderMove(ctx, raw), true
	default:
		return mcpCallToolResult{}, false
	}
}

func (s *mcpStdioServer) callDocList(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		ProjectID       string `json:"project_id"`
		FolderID        string `json:"folder_id"`
		IncludeArchived bool   `json:"include_archived"`
		Workspace       string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	query := url.Values{}
	if trimmed := strings.TrimSpace(args.ProjectID); trimmed != "" {
		if trimmed != "none" {
			if parsed, err := uuid.Parse(trimmed); err != nil || parsed == uuid.Nil {
				return toolErrorResult(usageError("project_id must be a valid UUID or none"))
			}
		}
		query.Set("project_id", trimmed)
	}
	if trimmed := strings.TrimSpace(args.FolderID); trimmed != "" {
		if trimmed != "none" {
			if parsed, err := uuid.Parse(trimmed); err != nil || parsed == uuid.Nil {
				return toolErrorResult(usageError("folder_id must be a valid UUID or none"))
			}
		}
		query.Set("folder_id", trimmed)
	}
	if args.IncludeArchived {
		query.Set("include_archived", "true")
	}
	path := docsPath
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
}

func (s *mcpStdioServer) callDocCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Title     string  `json:"title"`
		Content   *string `json:"content"`
		Icon      *string `json:"icon"`
		FolderID  *string `json:"folder_id"`
		ParentID  *string `json:"parent_id"`
		ProjectID *string `json:"project_id"`
		Private   bool    `json:"private"`
		Workspace string  `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Title) == "" {
		return toolErrorResult(usageError("title is required"))
	}
	if args.Private && ((args.FolderID != nil && strings.TrimSpace(*args.FolderID) != "") ||
		(args.ParentID != nil && strings.TrimSpace(*args.ParentID) != "") ||
		(args.ProjectID != nil && strings.TrimSpace(*args.ProjectID) != "")) {
		return toolErrorResult(usageError("private cannot be combined with folder_id, parent_id, or project_id"))
	}
	payload := map[string]any{"title": args.Title}
	if args.Content != nil {
		payload["content"] = *args.Content
	}
	if args.Icon != nil {
		payload["icon"] = *args.Icon
	}
	for field, val := range map[string]*string{
		"folder_id":  args.FolderID,
		"parent_id":  args.ParentID,
		"project_id": args.ProjectID,
	} {
		if val != nil && strings.TrimSpace(*val) != "" {
			parsed, err := uuid.Parse(strings.TrimSpace(*val))
			if err != nil || parsed == uuid.Nil {
				return toolErrorResult(usageError(field + " must be a valid UUID"))
			}
			payload[field] = parsed.String()
		}
	}
	endpoint := docsPath
	if args.Private {
		endpoint = docsPath + "/private"
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, endpoint, payload)
}

func (s *mcpStdioServer) callDocMove(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		DocID     string   `json:"doc_id"`
		FolderID  *string  `json:"folder_id"`
		ParentID  *string  `json:"parent_id"`
		Root      bool     `json:"root"`
		Position  *float64 `json:"position"`
		Workspace string   `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, err := uuid.Parse(strings.TrimSpace(args.DocID))
	if err != nil || id == uuid.Nil {
		return toolErrorResult(usageError("doc_id must be a valid UUID"))
	}
	folderSet := args.FolderID != nil && strings.TrimSpace(*args.FolderID) != ""
	parentSet := args.ParentID != nil && strings.TrimSpace(*args.ParentID) != ""
	targets := 0
	if folderSet {
		targets++
	}
	if parentSet {
		targets++
	}
	if args.Root {
		targets++
	}
	if targets == 0 {
		return toolErrorResult(usageError("specify one of folder_id, parent_id, or root=true"))
	}
	if targets > 1 {
		return toolErrorResult(usageError("folder_id, parent_id, and root are mutually exclusive"))
	}
	payload := map[string]any{
		"parent_id": nil,
		"folder_id": nil,
	}
	if folderSet {
		parsed, parseErr := uuid.Parse(strings.TrimSpace(*args.FolderID))
		if parseErr != nil || parsed == uuid.Nil {
			return toolErrorResult(usageError("folder_id must be a valid UUID"))
		}
		payload["folder_id"] = parsed.String()
	}
	if parentSet {
		parsed, parseErr := uuid.Parse(strings.TrimSpace(*args.ParentID))
		if parseErr != nil || parsed == uuid.Nil {
			return toolErrorResult(usageError("parent_id must be a valid UUID"))
		}
		payload["parent_id"] = parsed.String()
	}
	if args.Position != nil {
		if math.IsNaN(*args.Position) || math.IsInf(*args.Position, 0) {
			return toolErrorResult(usageError("position must be finite"))
		}
		payload["position"] = *args.Position
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, docPath(id.String())+"/move", payload)
}

func (s *mcpStdioServer) callDocRestore(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		DocID            string `json:"doc_id"`
		Revision         int    `json:"revision"`
		ExpectedRevision *int   `json:"expected_revision"`
		Workspace        string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, err := uuid.Parse(strings.TrimSpace(args.DocID))
	if err != nil || id == uuid.Nil {
		return toolErrorResult(usageError("doc_id must be a valid UUID"))
	}
	if args.Revision < 1 {
		return toolErrorResult(usageError("revision must be a positive integer"))
	}
	if args.ExpectedRevision != nil && *args.ExpectedRevision < 1 {
		return toolErrorResult(usageError("expected_revision must be a positive integer"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	var expRev int
	if args.ExpectedRevision != nil {
		expRev = *args.ExpectedRevision
	} else {
		var current docRow
		if err := client.Do(ctx, http.MethodGet, docPath(id.String()), nil, &current); err != nil {
			return toolErrorResult(err)
		}
		expRev = int(current.Revision)
	}
	payload := map[string]any{
		"target_revision":   args.Revision,
		"expected_revision": expRev,
	}
	var out json.RawMessage
	if err := client.Do(ctx, http.MethodPost, docPath(id.String())+"/rollback", payload, &out); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(out)
}

func (s *mcpStdioServer) callDocFolderList(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, docFoldersPath, nil)
}

func (s *mcpStdioServer) callDocFolderCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Name      string   `json:"name"`
		ParentID  *string  `json:"parent_id"`
		Position  *float64 `json:"position"`
		Workspace string   `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Name) == "" {
		return toolErrorResult(usageError("name is required"))
	}
	payload := map[string]any{"name": args.Name}
	if args.ParentID != nil && strings.TrimSpace(*args.ParentID) != "" {
		parsed, err := uuid.Parse(strings.TrimSpace(*args.ParentID))
		if err != nil || parsed == uuid.Nil {
			return toolErrorResult(usageError("parent_id must be a valid UUID"))
		}
		payload["parent_id"] = parsed.String()
	}
	if args.Position != nil {
		if math.IsNaN(*args.Position) || math.IsInf(*args.Position, 0) {
			return toolErrorResult(usageError("position must be finite"))
		}
		payload["position"] = *args.Position
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, docFoldersPath, payload)
}

func (s *mcpStdioServer) callDocFolderUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		FolderID  string   `json:"folder_id"`
		Name      *string  `json:"name"`
		Position  *float64 `json:"position"`
		Workspace string   `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, err := uuid.Parse(strings.TrimSpace(args.FolderID))
	if err != nil || id == uuid.Nil {
		return toolErrorResult(usageError("folder_id must be a valid UUID"))
	}
	payload := map[string]any{}
	if args.Name != nil {
		if strings.TrimSpace(*args.Name) == "" {
			return toolErrorResult(usageError("name cannot be empty"))
		}
		payload["name"] = *args.Name
	}
	if args.Position != nil {
		if math.IsNaN(*args.Position) || math.IsInf(*args.Position, 0) {
			return toolErrorResult(usageError("position must be finite"))
		}
		payload["position"] = *args.Position
	}
	if len(payload) == 0 {
		return toolErrorResult(usageError("provide name or position"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPatch, docFolderPath(id.String()), payload)
}

func (s *mcpStdioServer) callDocFolderMove(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		FolderID  string   `json:"folder_id"`
		ParentID  *string  `json:"parent_id"`
		Root      bool     `json:"root"`
		Position  *float64 `json:"position"`
		Workspace string   `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, err := uuid.Parse(strings.TrimSpace(args.FolderID))
	if err != nil || id == uuid.Nil {
		return toolErrorResult(usageError("folder_id must be a valid UUID"))
	}
	parentSet := args.ParentID != nil && strings.TrimSpace(*args.ParentID) != ""
	if !parentSet && !args.Root {
		return toolErrorResult(usageError("specify either parent_id or root=true"))
	}
	if parentSet && args.Root {
		return toolErrorResult(usageError("parent_id and root are mutually exclusive"))
	}
	payload := map[string]any{
		"parent_id": nil,
	}
	if parentSet {
		parsed, parseErr := uuid.Parse(strings.TrimSpace(*args.ParentID))
		if parseErr != nil || parsed == uuid.Nil {
			return toolErrorResult(usageError("parent_id must be a valid UUID"))
		}
		payload["parent_id"] = parsed.String()
	}
	if args.Position != nil {
		if math.IsNaN(*args.Position) || math.IsInf(*args.Position, 0) {
			return toolErrorResult(usageError("position must be finite"))
		}
		payload["position"] = *args.Position
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, docFolderPath(id.String())+"/move", payload)
}
