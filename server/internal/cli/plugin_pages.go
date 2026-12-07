package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

var pluginDataKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type pluginDataWrite struct {
	ProjectID string          `json:"project_id,omitempty"`
	Value     json.RawMessage `json:"value"`
}

func validatePluginDataKeyFlag(key string) error {
	if !pluginDataKeyPattern.MatchString(key) {
		return usageErrorf(
			"invalid plugin data key %q: expected 1 to 64 ASCII letters, digits, dots, underscores, or hyphens starting with a letter or digit (for example \"daily-report\")",
			truncateRejected(key),
		)
	}
	return nil
}

func putPluginData(ctx context.Context, client *Client, plugin, key string, input pluginDataWrite) error {
	if id, err := uuid.Parse(plugin); err != nil || id == uuid.Nil {
		return usageError("expected a plugin UUID")
	}
	if err := validatePluginDataKeyFlag(key); err != nil {
		return err
	}
	if len(bytes.TrimSpace(input.Value)) == 0 {
		return usageError("value is required; pass a JSON object or array of row objects (for example '{\"count\":1}')")
	}
	if !json.Valid(input.Value) {
		return usageErrorf(
			"invalid plugin data value %q: expected a JSON object or array of row objects (for example '{\"count\":1}' or '[{\"id\":\"1\",\"status\":\"ok\"}]')",
			truncateRejected(string(input.Value)),
		)
	}
	return client.Do(ctx, http.MethodPut, "/api/plugins/"+url.PathEscape(plugin)+"/data/"+url.PathEscape(key), input, nil)
}

// deletePluginData deletes one key and reports whether a row was removed;
// deleting a key that does not exist succeeds and removes nothing.
func deletePluginData(ctx context.Context, client *Client, plugin, key, project string) (bool, error) {
	if id, err := uuid.Parse(plugin); err != nil || id == uuid.Nil {
		return false, usageError("expected a plugin UUID")
	}
	if err := validatePluginDataKeyFlag(key); err != nil {
		return false, err
	}
	path := "/api/plugins/" + url.PathEscape(plugin) + "/data/" + url.PathEscape(key)
	if project != "" {
		path += "?" + url.Values{"project_id": {project}}.Encode()
	}
	var headers http.Header
	if err := client.do(ctx, http.MethodDelete, path, nil, nil, &headers); err != nil {
		return false, err
	}
	count := headers.Get("X-Baton-Removed")
	if count == "" {
		// The CLI and the server upgrade independently: a server that does not
		// send the count has still made sure the key is gone.
		return true, nil
	}
	removed, err := strconv.ParseInt(count, 10, 64)
	if err != nil || removed < 0 {
		return false, errors.New("the server did not report how many rows the delete removed")
	}
	return removed > 0, nil
}

func pluginCommand(deps Deps) *cobra.Command {
	root := &cobra.Command{Use: "plugin", Short: "Work with installed plugins"}
	addOutputFlag(root)
	data := &cobra.Command{Use: "data", Short: "Manage plugin data"}
	var project, value string
	put := &cobra.Command{Use: "put <plugin-id> <key> --value <json>", Short: "Store a JSON object or rows for an installed plugin", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if id, err := uuid.Parse(args[0]); err != nil || id == uuid.Nil {
				return usageError("expected a plugin UUID")
			}
			if err := validatePluginDataKeyFlag(args[1]); err != nil {
				return err
			}
			if !cmd.Flags().Changed("value") || strings.TrimSpace(value) == "" {
				return usageError("--value is required; pass a JSON object or array of row objects (for example --value '{\"count\":1}')")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			if err := putPluginData(cmd.Context(), client, args[0], args[1], pluginDataWrite{ProjectID: project, Value: json.RawMessage(value)}); err != nil {
				return err
			}
			if jsonOutput(cmd) {
				out := map[string]any{"ok": true, "plugin_id": args[0], "key": args[1]}
				if project != "" {
					out["project_id"] = project
				}
				raw, _ := json.Marshal(out)
				return printJSON(cmd, client, raw)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Stored plugin data key %q for plugin %s\n", terminalText(args[1]), terminalText(args[0]))
			return err
		}}
	put.Flags().StringVar(&project, "project", "", "Project UUID for a project-scoped key")
	put.Flags().StringVar(&value, "value", "", "JSON object or array of rows")
	var deleteProject string
	remove := &cobra.Command{Use: "delete <plugin-id> <key>", Short: "Delete one key of an installed plugin's data", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			deleted, err := deletePluginData(cmd.Context(), client, args[0], args[1], deleteProject)
			if err != nil {
				return err
			}
			if jsonOutput(cmd) {
				out := map[string]any{"ok": true, "deleted": deleted, "plugin_id": args[0], "key": args[1]}
				if deleteProject != "" {
					out["project_id"] = deleteProject
				}
				raw, _ := json.Marshal(out)
				return printJSON(cmd, client, raw)
			}
			if !deleted {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "No plugin data key %q for plugin %s; nothing deleted\n", terminalText(args[1]), terminalText(args[0]))
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Deleted plugin data key %q for plugin %s\n", terminalText(args[1]), terminalText(args[0]))
			return err
		}}
	remove.Flags().StringVar(&deleteProject, "project", "", "Project UUID of a project-scoped key")
	data.AddCommand(put, remove)
	root.AddCommand(data)
	return root
}

func aggregateIssues(ctx context.Context, client *Client, project, group string, filters json.RawMessage) (json.RawMessage, error) {
	query := url.Values{}
	if project != "" {
		query.Set("project_id", project)
	}
	if group != "" {
		query.Set("group_by", group)
	}
	if len(filters) > 0 {
		if !json.Valid(filters) {
			return nil, usageErrorf(
				"--filters must be a valid JSON filter object (for example '{\"status_keys\":[\"todo\"],\"priority\":\"high\"}'), got %q",
				truncateRejected(string(filters)),
			)
		}
		query.Set("filters", string(filters))
	}
	var result json.RawMessage
	err := client.Do(ctx, http.MethodGet, "/api/issues/aggregate?"+query.Encode(), nil, &result)
	return result, err
}

func issueAggregateCommand(deps Deps) *cobra.Command {
	var project, group, filters string
	cmd := &cobra.Command{Use: "aggregate", Short: "Count visible issues using saved-view filters", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		client, err := workspaceClient(cmd, deps)
		if err != nil {
			return err
		}
		result, err := aggregateIssues(cmd.Context(), client, project, group, json.RawMessage(filters))
		if err != nil {
			return err
		}
		return printJSON(cmd, client, result)
	}}
	cmd.Flags().StringVar(&project, "project", "", "Project UUID")
	cmd.Flags().StringVar(&group, "group-by", "", "status, type, label, assignee or property:<uuid>")
	cmd.Flags().StringVar(&filters, "filters", "", "Saved-view filter object as JSON")
	return cmd
}

func (s *mcpStdioServer) callPluginDataPut(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Plugin    string `json:"plugin_id"`
		Key       string `json:"key"`
		Workspace string `json:"workspace"`
		pluginDataWrite
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	if err := putPluginData(ctx, client, args.Plugin, args.Key, args.pluginDataWrite); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(map[string]bool{"ok": true})
}

func (s *mcpStdioServer) callPluginDataDelete(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Plugin    string `json:"plugin_id"`
		Key       string `json:"key"`
		Project   string `json:"project_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	deleted, err := deletePluginData(ctx, client, args.Plugin, args.Key, args.Project)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(map[string]bool{"ok": true, "deleted": deleted})
}

func (s *mcpStdioServer) callIssueAggregate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Project   string          `json:"project_id"`
		Group     string          `json:"group_by"`
		Filters   json.RawMessage `json:"filters"`
		Workspace string          `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	result, err := aggregateIssues(ctx, client, args.Project, args.Group, args.Filters)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(result)
}
