package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

type docArguments struct {
	Workspace  string  `json:"workspace"`
	DocID      string  `json:"doc_id"`
	Old        *string `json:"old"`
	New        *string `json:"new"`
	ReplaceAll bool    `json:"replace_all"`
	Summary    string  `json:"summary"`
	Revision   int     `json:"revision"`
	Thread     string  `json:"thread"`
	Parent     string  `json:"parent"`
	Body       *string `json:"body"`
	Query      string  `json:"query"`
}

func requestDocOperation(ctx context.Context, client *Client, operation string, a docArguments) (json.RawMessage, error) {
	path := docPath(a.DocID)
	if operation != "search" {
		id, e := uuid.Parse(a.DocID)
		if e != nil || id == uuid.Nil {
			return nil, usageError("doc_id must be a valid UUID")
		}
	}
	method := http.MethodGet
	var payload map[string]any
	switch operation {
	case "edit":
		if a.Old == nil || *a.Old == "" || a.New == nil {
			return nil, usageError("provide a nonempty old quote and new text")
		}
		method = http.MethodPost
		path += "/edit"
		payload = map[string]any{"old": *a.Old, "new": *a.New, "replace_all": a.ReplaceAll, "summary": a.Summary}
	case "history":
		path += "/revisions"
		if a.Revision < 0 {
			return nil, usageError("revision must be positive")
		}
		if a.Revision > 0 {
			path += "/" + strconv.Itoa(a.Revision)
		}
	case "comment_list":
		path += "/comments"
		if a.Thread != "" {
			path += "?thread=" + url.QueryEscape(a.Thread)
		}
	case "comment_add":
		if a.Body == nil || strings.TrimSpace(*a.Body) == "" {
			return nil, usageError("provide a comment body")
		}
		path += "/comments"
		method = http.MethodPost
		payload = map[string]any{"body": *a.Body}
		if a.Parent != "" {
			payload["parent_id"] = a.Parent
		}
	case "search":
		if strings.TrimSpace(a.Query) == "" {
			return nil, usageError("provide a search query")
		}
		path = "/api/search?category=doc&q=" + url.QueryEscape(a.Query)
	default:
		return nil, usageError("unknown document operation")
	}
	var body any
	if payload != nil {
		body = payload
	}
	var result json.RawMessage
	if err := client.Do(ctx, method, path, body, &result); err != nil {
		var api *APIError
		if errors.As(err, &api) && (api.Status == 404 || api.Status == 405) {
			return nil, fmt.Errorf("%w. Check the document ID and access. If this endpoint is unavailable, upgrade the Baton server", err)
		}
		return nil, err
	}
	return result, nil
}

func docOperationCommand(deps Deps, op, use, description string) *cobra.Command {
	var a docArguments
	args := cobra.PositionalArgs(cobra.ExactArgs(1))
	if op != "search" {
		args = uuidArgs("doc-id")
	}
	cmd := &cobra.Command{Use: use, Short: description, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
		a.DocID = args[0]
		a.Query = args[0]
		var err error
		switch op {
		case "edit":
			a.Old, err = readTextSource(cmd, "old", nil, true)
			if err != nil {
				return err
			}
			a.New, err = readDocumentWriteSource(cmd, "new", nil, true)
		case "comment_add":
			a.Body, err = readTextSource(cmd, "body", nil, true)
		}
		if err != nil {
			return err
		}
		client, err := workspaceClient(cmd, deps)
		if err != nil {
			return err
		}
		if op == "edit" {
			replaced := func() (string, error) { return *a.Old, nil }
			if err := publishMarkdown(cmd.Context(), client, "new text", a.New, nil, replaced, uploadLocalFilesHint); err != nil {
				return err
			}
		}
		result, err := requestDocOperation(cmd.Context(), client, op, a)
		if err != nil {
			return err
		}
		return printJSON(cmd, client, result)
	}}
	flags := cmd.Flags()
	switch op {
	case "edit":
		for _, field := range []string{"old", "new"} {
			flags.String(field, "", field+" text")
			flags.String(field+"-file", "", "Read "+field+" text from a file")
		}
		flags.BoolVar(&a.ReplaceAll, "replace-all", false, "Replace every match")
		flags.StringVar(&a.Summary, "summary", "", "Revision summary")
	case "history":
		flags.IntVar(&a.Revision, "revision", 0, "Read a specific revision")
	case "comment_list":
		flags.StringVar(&a.Thread, "thread", "", "Read a specific discussion thread")
	case "comment_add":
		flags.StringVar(&a.Parent, "parent", "", "Reply to this comment")
		flags.String("body", "", "Comment Markdown")
		flags.String("body-file", "", "Read comment Markdown from a file")
	}
	return cmd
}

func (s *mcpStdioServer) callDocOperation(ctx context.Context, name string, raw json.RawMessage) mcpCallToolResult {
	var a docArguments
	if err := decodeToolArgs(raw, &a); err != nil {
		return toolErrorResult(err)
	}
	c, _, err := s.resolveWorkspaceClient(ctx, a.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	data, err := requestDocOperation(ctx, c, strings.TrimPrefix(name, "baton_doc_"), a)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(data)
}
