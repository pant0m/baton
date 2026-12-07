package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

func issuePropertyMCPTools() []mcpToolDefinition {
	return []mcpToolDefinition{
		{
			Name: "baton_issue_property_list",
			Description: "List the workspace's custom issue properties with their kind and options. " +
				"Pass issue to also get that issue's current value of each property (null when unset).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Optional issue identifier (for example BAT-12) or UUID whose values to include.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Optional workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
		{
			Name: "baton_issue_property_set",
			Description: "Set or clear one custom property on an issue. The value's JSON type follows the property's kind: " +
				`text, url and select take a string; date takes "YYYY-MM-DD"; number a number; checkbox true or false; ` +
				`multi_select an array of option strings; actor {"type":"member"|"agent","id":"<uuid>"}; multi_actor an array of those. ` +
				"Pass clear: true or a null value to remove it. A rejected value comes back with the allowed options. Non-Chief issue runs may only set properties on their bound issue.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "property"},
				"properties": map[string]any{
					"issue": map[string]any{
						"type":        "string",
						"description": "Issue identifier (for example BAT-12) or UUID.",
					},
					"property": map[string]any{
						"type":        "string",
						"description": "Property name (case-insensitive) or UUID, as listed by baton_issue_property_list.",
					},
					"value": map[string]any{
						"type":        []string{"string", "number", "boolean", "array", "object", "null"},
						"description": "The new value, typed by the property's kind.",
					},
					"clear": map[string]any{
						"type":        "boolean",
						"description": "Remove the value instead of setting one.",
					},
					"workspace": map[string]any{
						"type":        "string",
						"description": "Optional workspace slug or UUID override.",
					},
				},
				"additionalProperties": false,
			},
		},
	}
}

func (s *mcpStdioServer) callIssuePropertyList(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	if issue := strings.TrimSpace(args.Issue); issue != "" {
		listing, err := issuePropertyValues(ctx, client, issue)
		if err != nil {
			return toolErrorResult(err)
		}
		return toolSuccessResult(listing)
	}
	var response json.RawMessage
	if err := client.Do(ctx, http.MethodGet, issuePropertiesPath, nil, &response); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(response)
}

func (s *mcpStdioServer) callIssuePropertySet(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string          `json:"issue"`
		Property  string          `json:"property"`
		Value     json.RawMessage `json:"value"`
		Clear     bool            `json:"clear"`
		Workspace string          `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	issue, ref := strings.TrimSpace(args.Issue), strings.TrimSpace(args.Property)
	if issue == "" || ref == "" {
		return toolErrorResult(usageError("issue and property are required"))
	}
	value := bytes.TrimSpace(args.Value)
	isNull := len(value) == 0 || string(value) == "null"
	switch {
	case args.Clear && !isNull:
		return toolErrorResult(usageError("cannot give a value with clear"))
	case !args.Clear && len(value) == 0:
		return toolErrorResult(usageError("value is required; pass clear: true to remove it"))
	case isNull:
		value = []byte("null")
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	properties, err := listIssuePropertyDefinitions(ctx, client)
	if err != nil {
		return toolErrorResult(err)
	}
	property, err := resolveIssueProperty(properties, ref)
	if err != nil {
		return toolErrorResult(err)
	}
	change, err := setIssuePropertyValue(ctx, client, issue, property, value)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(change)
}
