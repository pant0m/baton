package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

func chiefOpsMCPTools() []mcpToolDefinition {
	return []mcpToolDefinition{
		{
			Name:        "baton_chat_history",
			Description: "Read paginated message history for the current chat run (defaults to BATON_CHAT_ID). Use to inspect earlier turns past the prompt window or verify prior reports.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"chat_id":         map[string]any{"type": "string", "description": "Optional chat UUID (defaults to BATON_CHAT_ID in run context)."},
					"limit":           map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Maximum turns to return (default 50)."},
					"before_turn_seq": map[string]any{"type": "integer", "minimum": 1, "description": "Return turns strictly before this turn sequence."},
					"workspace":       map[string]any{"type": "string", "description": "Optional workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_wakeup_checkin",
			Description: "Record a silent check-in for the active wakeup run when no user-visible report is needed, suppressing chat wakeup divider clutter while preserving run audit.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"wakeup_id": map[string]any{"type": "string", "description": "Optional wakeup UUID (defaults to BATON_WAKEUP_ID or current wakeup run)."},
					"note":      map[string]any{"type": "string", "description": "Optional audit note recorded on the run and wakeup."},
					"workspace": map[string]any{"type": "string", "description": "Optional workspace slug or UUID override."},
				},
				"additionalProperties": false,
			},
		},
	}
}

func isChiefOpsMCPTool(name string) bool {
	for _, t := range chiefOpsMCPTools() {
		if t.Name == name {
			return true
		}
	}
	return false
}

func isChiefOpsReadOnlyMCPTool(name string) bool {
	switch name {
	case "baton_chat_history", "baton_wakeup_checkin":
		return true
	default:
		return false
	}
}

func (s *mcpStdioServer) callChiefOpsTool(ctx context.Context, name string, raw json.RawMessage) (mcpCallToolResult, bool) {
	switch name {
	case "baton_chat_history":
		return s.callChatHistory(ctx, raw), true
	case "baton_wakeup_checkin":
		return s.callWakeupCheckin(ctx, raw), true
	default:
		return mcpCallToolResult{}, false
	}
}

func (s *mcpStdioServer) callChatHistory(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		ChatID        string `json:"chat_id"`
		Limit         int    `json:"limit"`
		BeforeTurnSeq int64  `json:"before_turn_seq"`
		Workspace     string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	path, err := chatHistoryPath(args.ChatID, args.Limit, args.BeforeTurnSeq)
	if err != nil {
		return toolErrorResult(err)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
}

func (s *mcpStdioServer) callWakeupCheckin(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		WakeupID  string `json:"wakeup_id"`
		Note      string `json:"note"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	path, err := wakeupCheckinPath(args.WakeupID)
	if err != nil {
		return toolErrorResult(err)
	}
	payload := map[string]any{}
	if strings.TrimSpace(args.Note) != "" {
		payload["note"] = args.Note
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, path, payload)
}
