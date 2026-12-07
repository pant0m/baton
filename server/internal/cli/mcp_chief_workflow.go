package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

func chiefWorkflowMCPTools() []mcpToolDefinition {
	return []mcpToolDefinition{
		{
			Name:        "baton_update_issue",
			Description: "Update an issue's title, description or done checks. Chief of Staff runs may edit any issue in the workspace. Other runs may edit the title and description of their own issue. No run may change the done checks of its own issue.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue"},
				"properties": map[string]any{
					"issue":       map[string]any{"type": "string", "description": "Issue identifier or UUID."},
					"title":       map[string]any{"type": "string", "description": "New issue title."},
					"description": map[string]any{"type": "string", "description": "Full replacement description. An empty string clears it."},
					"revision":    map[string]any{"type": "integer", "minimum": 1, "description": "Only edit at this issue revision."},
					"done_checks": doneChecksMCPSchema,
					"workspace":   map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_create_agent",
			Description: "Create an agent. Requires a workspace administrator or a Chief of Staff run started by one.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name"},
				"properties": map[string]any{
					"name":                  map[string]any{"type": "string", "description": "Agent display name."},
					"description":           map[string]any{"type": "string", "description": "Optional short description of the agent's role."},
					"instructions":          map[string]any{"type": "string", "description": "Optional system instructions for the agent."},
					"runtime_id":            map[string]any{"type": "string", "description": "Workspace runtime UUID (from baton_list_runtimes), or 'none' to leave the agent unbound."},
					"model":                 map[string]any{"type": "string", "description": "Model ID (from baton_list_runtime_models). Omit to use the runtime's configured default."},
					"thinking_level":        map[string]any{"type": "string", "enum": []string{"", "off", "minimal", "low", "medium", "high", "xhigh", "max"}, "description": "Reasoning effort level (omit or '' for runtime default)."},
					"max_concurrency":       map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "description": "Maximum concurrent runs for this agent (1 to 50, default 1)."},
					"visibility":            map[string]any{"type": "string", "enum": []string{"workspace", "members", "private"}, "description": "Defaults to workspace."},
					"shared_user_ids":       map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}, "description": "Workspace member user UUIDs when visibility is 'members'."},
					"conversation_starters": map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"label", "prompt"}, "properties": map[string]any{"label": map[string]any{"type": "string"}, "prompt": map[string]any{"type": "string"}}, "additionalProperties": false}, "description": "Optional chat starter prompts (up to 6)."},
					"workspace":             map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_list_runtimes",
			Description: "List workspace runtimes with machine name, CLI kind, and online status. Use baton_list_runtime_models for a selected runtime's default model.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workspace": map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_list_runtime_models",
			Description: "List models on an online runtime, including default_model when the runtime reports one. Requires a workspace administrator or a Chief of Staff run started by one.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"runtime_id"},
				"properties": map[string]any{
					"runtime_id": map[string]any{"type": "string", "description": "Workspace runtime UUID."},
					"workspace":  map[string]any{"type": "string", "description": "Workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
	}
}

func (s *mcpStdioServer) callUpdateIssue(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		Workspace string `json:"workspace"`
		issueTextUpdate
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	if err := args.issueTextUpdate.validate(); err != nil {
		return toolErrorResult(err)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPatch, issuePath(ref), args.issueTextUpdate)
}

func (s *mcpStdioServer) callCreateAgent(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Name           string  `json:"name"`
		Description    *string `json:"description"`
		Instructions   *string `json:"instructions"`
		RuntimeID      *string `json:"runtime_id"`
		Model          *string `json:"model"`
		ThinkingLevel        *string   `json:"thinking_level"`
		MaxConcurrency       *int      `json:"max_concurrency"`
		Visibility           *string   `json:"visibility"`
		SharedUserIDs        *[]string `json:"shared_user_ids"`
		ConversationStarters *[]struct {
			Label  string `json:"label"`
			Prompt string `json:"prompt"`
		} `json:"conversation_starters"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Name) == "" {
		return toolErrorResult(usageError("name is required"))
	}
	input := map[string]any{"name": args.Name}
	if args.SharedUserIDs != nil {
		input["shared_user_ids"] = *args.SharedUserIDs
	}
	if args.Visibility != nil {
		if err := validateAgentVisibilityFlag(*args.Visibility); err != nil {
			return toolErrorResult(usageError("visibility must be workspace, members, or private"))
		}
		input["visibility"] = *args.Visibility
	}
	for field, value := range map[string]*string{
		"description": args.Description, "instructions": args.Instructions, "model": args.Model, "thinking_level": args.ThinkingLevel,
	} {
		if value != nil {
			input[field] = *value
		}
	}
	if args.RuntimeID != nil {
		id, err := parseRuntimeIDFlag(*args.RuntimeID)
		if err != nil {
			return toolErrorResult(usageError("runtime_id must be a runtime UUID or none"))
		}
		input["runtime_id"] = id
	}
	if args.MaxConcurrency != nil {
		if *args.MaxConcurrency < 1 {
			return toolErrorResult(usageError("max_concurrency must be at least 1"))
		}
		input["max_concurrency"] = *args.MaxConcurrency
	}
	if args.ConversationStarters != nil {
		input["conversation_starters"] = *args.ConversationStarters
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, agentsPath, input)
}

func (s *mcpStdioServer) callListRuntimes(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, runtimesPath, nil)
}

func (s *mcpStdioServer) callListRuntimeModels(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		RuntimeID string `json:"runtime_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	path, err := runtimeModelsPath(args.RuntimeID)
	if err != nil {
		return toolErrorResult(err)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
}

func (s *mcpStdioServer) callWorkspaceJSON(ctx context.Context, workspace, method, path string, input any) mcpCallToolResult {
	client, _, err := s.resolveWorkspaceClient(ctx, workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	var raw json.RawMessage
	if err := client.Do(ctx, method, path, input, &raw); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(raw)
}

var doneChecksMCPSchema = map[string]any{
	"type":     "array",
	"maxItems": 3,
	"items": map[string]any{
		"type":     "object",
		"required": []string{"name", "command"},
		"properties": map[string]any{
			"name":            map[string]any{"type": "string", "description": "Check name, without ':'."},
			"command":         map[string]any{"type": "string", "description": "Shell command run in the run's working directory."},
			"timeout_seconds": map[string]any{"type": "integer", "minimum": 5, "maximum": 600, "description": "Defaults to 120."},
		},
		"additionalProperties": false,
	},
	"description": "Commands Baton runs before a run on the issue completes; the run fails if one fails. On update the list replaces the current one, and an empty list clears it.",
}
