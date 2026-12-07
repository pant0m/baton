package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

func chiefOpsMCPTools() []mcpToolDefinition {
	wsProp := map[string]any{"type": "string", "description": "Workspace slug or UUID override."}
	return []mcpToolDefinition{
		{
			Name:        "baton_chat_history",
			Description: "Read paginated message history for the current chat run (defaults to BATON_CHAT_ID). Use to inspect earlier turns past the prompt window or verify prior reports.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"chat_id":         map[string]any{"type": "string", "format": "uuid", "description": "Optional chat UUID (defaults to BATON_CHAT_ID in run context)."},
					"limit":           map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Maximum number of turns to return per page (1 to 200, default 50)."},
					"before_turn_seq": map[string]any{"type": "integer", "minimum": 1, "description": "Pagination cursor for older turns: pass next_before_turn_seq from the previous response to fetch turns strictly before that turn sequence."},
					"workspace":       wsProp,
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
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_edit_issue_description",
			Description: "Surgically replace an exact unique substring in an issue description with optional revision check. Non-Chief issue runs may only edit their bound issue.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "old_text", "new_text"},
				"properties": map[string]any{
					"issue":                map[string]any{"type": "string", "description": "Issue identifier or UUID."},
					"old_text":             map[string]any{"type": "string", "description": "Exact existing substring (must match uniquely)."},
					"new_text":             map[string]any{"type": "string", "description": "Replacement text."},
					"revision":             map[string]any{"type": "integer", "minimum": 1, "description": "Expected overall issue revision (from baton_get_issue) for optimistic concurrency; fails with stale_revision if title or description changed. Prefer description_revision when title changes should not conflict."},
					"description_revision": map[string]any{"type": "integer", "minimum": 1, "description": "Expected description revision; title changes do not affect it."},
					"workspace":            wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_delete_issue",
			Description: "Delete an issue. Agent run tokens may only delete issues they themselves created, and cannot delete their own active bound issue.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue"},
				"properties": map[string]any{
					"issue":     map[string]any{"type": "string", "description": "Issue identifier or UUID."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_mark_duplicate",
			Description: "Mark an issue as a duplicate of another issue, or pass null/empty duplicate_of to clear.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue"},
				"properties": map[string]any{
					"issue":        map[string]any{"type": "string", "description": "Issue identifier or UUID."},
					"duplicate_of": map[string]any{"type": []string{"string", "null"}, "description": "Canonical issue identifier/UUID, or null to clear."},
					"workspace":    wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_resolve_comment",
			Description: "Resolve or unresolve a comment thread on an issue. Non-Chief issue runs may only resolve comments on their bound issue.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "comment_id"},
				"properties": map[string]any{
					"issue":      map[string]any{"type": "string", "description": "Issue identifier or UUID."},
					"comment_id": map[string]any{"type": "string", "description": "Comment UUID."},
					"resolved":   map[string]any{"type": "boolean", "description": "Defaults to true."},
					"workspace":  wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_list_issue_runs",
			Description: "List agent runs for an issue, optionally including descendant sub-issues.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue"},
				"properties": map[string]any{
					"issue":               map[string]any{"type": "string", "description": "Issue identifier (for example BAT-12) or UUID."},
					"status":              map[string]any{"type": "string", "enum": []string{"queued", "claimed", "running", "completed", "failed", "cancelled"}, "description": "Optional run status filter."},
					"limit":               map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Maximum number of runs to return (1 to 200, default 50)."},
					"include_descendants": map[string]any{"type": "boolean", "description": "When true, include runs of sub-issues."},
					"workspace":           wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_get_issue_usage",
			Description: "Get token and cost usage totals for an issue, optionally including descendant sub-issues.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue"},
				"properties": map[string]any{
					"issue":               map[string]any{"type": "string", "description": "Issue identifier or UUID."},
					"include_descendants": map[string]any{"type": "boolean", "description": "When true, aggregate usage across sub-issues."},
					"workspace":           wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_react_issue",
			Description: "Toggle or remove an emoji reaction on an issue. Non-Chief issue runs may only react to their bound issue.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "emoji"},
				"properties": map[string]any{
					"issue":     map[string]any{"type": "string", "description": "Issue identifier or UUID."},
					"emoji":     map[string]any{"type": "string", "description": "Emoji reaction string."},
					"remove":    map[string]any{"type": "boolean", "description": "When true, remove instead of toggling."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_manage_issue_subscriber",
			Description: "Subscribe or unsubscribe a workspace member on an issue (workspace owner/admin, issue assignee/owner, or self).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "user_id", "subscribed"},
				"properties": map[string]any{
					"issue":      map[string]any{"type": "string", "description": "Issue identifier or UUID."},
					"user_id":    map[string]any{"type": "string", "description": "Workspace member user UUID."},
					"subscribed": map[string]any{"type": "boolean", "description": "True to subscribe, false to unsubscribe."},
					"workspace":  wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_cancel_run",
			Description: "Cancel a queued or active issue run (Chief of Staff or workspace member).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id"},
				"properties": map[string]any{
					"run_id":    map[string]any{"type": "string", "format": "uuid", "description": "Issue run UUID to cancel."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_get_run",
			Description: "Get an issue run, including its evidence level (checked, self_reported, no_change or check_failed) and verification results.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id"},
				"properties": map[string]any{
					"run_id":    map[string]any{"type": "string", "format": "uuid", "description": "Issue run UUID."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_rerun_run",
			Description: "Retry a failed or cancelled issue run (Chief of Staff or workspace member).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id"},
				"properties": map[string]any{
					"run_id":    map[string]any{"type": "string", "format": "uuid", "description": "Failed or cancelled issue run UUID to retry."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_get_agent",
			Description: "Get details for a workspace agent.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"agent_id"},
				"properties": map[string]any{
					"agent_id":  map[string]any{"type": "string", "format": "uuid", "description": "Workspace agent UUID."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_update_agent",
			Description: "Update an agent's profile, instructions, runtime, model, visibility, or conversation_starters (admin or admin-originated Chief; env_vars/custom_args are forbidden for run tokens).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"agent_id"},
				"properties": map[string]any{
					"agent_id":              map[string]any{"type": "string", "format": "uuid", "description": "Workspace agent UUID."},
					"name":                  map[string]any{"type": "string", "description": "Updated agent display name."},
					"description":           map[string]any{"type": "string", "description": "Updated short description."},
					"instructions":          map[string]any{"type": "string", "description": "Updated system instructions."},
					"runtime_id":            map[string]any{"type": "string", "description": "Workspace runtime UUID (from baton_list_runtimes), or 'none' to unbind the agent."},
					"model":                 map[string]any{"type": "string", "description": "Model ID (from baton_list_runtime_models), or '' to reset to runtime default."},
					"thinking_level":        map[string]any{"type": "string", "enum": []string{"", "off", "minimal", "low", "medium", "high", "xhigh", "max"}, "description": "Reasoning effort level (pass '' to reset to runtime default)."},
					"max_concurrency":       map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "description": "Maximum concurrent runs for this agent (1 to 50)."},
					"visibility":            map[string]any{"type": "string", "enum": []string{"workspace", "members", "private"}, "description": "Agent visibility scope."},
					"shared_user_ids":       map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}, "description": "Member user UUIDs when visibility is 'members'."},
					"conversation_starters": map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"label", "prompt"}, "properties": map[string]any{"label": map[string]any{"type": "string"}, "prompt": map[string]any{"type": "string"}}, "additionalProperties": false}, "description": "Chat starter prompts (up to 6; pass [] to clear)."},
					"workspace":             wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_archive_agent",
			Description: "Archive an agent after user confirmation (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"agent_id"},
				"properties": map[string]any{
					"agent_id":  map[string]any{"type": "string", "format": "uuid", "description": "Workspace agent UUID."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_restore_agent",
			Description: "Restore an archived agent (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"agent_id"},
				"properties": map[string]any{
					"agent_id":  map[string]any{"type": "string", "format": "uuid", "description": "Archived workspace agent UUID."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_agent_skills_list",
			Description: "List skills bound to an agent.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"agent_id"},
				"properties": map[string]any{
					"agent_id":  map[string]any{"type": "string", "format": "uuid", "description": "Workspace agent UUID."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_agent_skills_set",
			Description: "Replace the exact set of skills bound to an agent (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"agent_id", "skill_ids"},
				"properties": map[string]any{
					"agent_id":  map[string]any{"type": "string", "format": "uuid", "description": "Workspace agent UUID."},
					"skill_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}, "description": "Exact list of skill UUIDs to keep bound (pass [] to unbind all)."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name: "baton_app_list", Description: "List workspace apps and visible agent grants.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"workspace": wsProp}, "additionalProperties": false},
		},
		{
			Name: "baton_app_grant", Description: "Set an agent's remote app grant (admin or admin-originated Chief).",
			InputSchema: map[string]any{"type": "object", "required": []string{"agent_id", "app_id", "account_scope"},
				"properties": map[string]any{
					"agent_id": map[string]any{"type": "string"}, "app_id": map[string]any{"type": "string"},
					"account_scope": map[string]any{"type": "string", "enum": []string{"team", "personal"}},
					"enabled":       map[string]any{"type": "boolean"}, "workspace": wsProp,
				}, "additionalProperties": false},
		},
		{
			Name:        "baton_skill_list",
			Description: "List workspace skills.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_skill_get",
			Description: "Get a workspace skill by UUID.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"skill_id"},
				"properties":           map[string]any{"skill_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_skill_create",
			Description: "Create a workspace skill (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name", "content"},
				"properties": map[string]any{
					"name":        map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
					"content":     map[string]any{"type": "string"},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_skill_update",
			Description: "Update a workspace skill (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"skill_id"},
				"properties": map[string]any{
					"skill_id":    map[string]any{"type": "string"},
					"name":        map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
					"content":     map[string]any{"type": "string"},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_skill_search",
			Description: "Search workspace skills by name or description substring.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"query"},
				"properties":           map[string]any{"query": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_squad_create",
			Description: "Create a workspace squad after user confirmation (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name", "leader_agent_id", "members"},
				"properties": map[string]any{
					"name":            map[string]any{"type": "string"},
					"description":     map[string]any{"type": "string"},
					"instructions":    map[string]any{"type": "string"},
					"mode":            map[string]any{"type": "string", "enum": []string{"leader_dispatch", "direct_handoff", "parallel_review", "maker_checker"}},
					"leader_agent_id": map[string]any{"type": "string"},
					"members":         map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"member_type", "member_id"}, "properties": map[string]any{"member_type": map[string]any{"type": "string", "enum": []string{"agent", "member"}}, "member_id": map[string]any{"type": "string"}, "role": map[string]any{"type": "string"}}, "additionalProperties": false}},
					"workspace":       wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_squad_update",
			Description: "Update a workspace squad after user confirmation (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"squad_id"},
				"properties": map[string]any{
					"squad_id":        map[string]any{"type": "string"},
					"name":            map[string]any{"type": "string"},
					"description":     map[string]any{"type": "string"},
					"instructions":    map[string]any{"type": "string"},
					"mode":            map[string]any{"type": "string", "enum": []string{"leader_dispatch", "direct_handoff", "parallel_review", "maker_checker"}},
					"leader_agent_id": map[string]any{"type": "string"},
					"members":         map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"member_type", "member_id"}, "properties": map[string]any{"member_type": map[string]any{"type": "string", "enum": []string{"agent", "member"}}, "member_id": map[string]any{"type": "string"}, "role": map[string]any{"type": "string"}}, "additionalProperties": false}},
					"workspace":       wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_squad_archive",
			Description: "Archive a workspace squad after user confirmation (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"squad_id"},
				"properties":           map[string]any{"squad_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_squad_member_add",
			Description: "Add or update a member in a workspace squad (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"squad_id", "member_type", "member_id"},
				"properties": map[string]any{
					"squad_id":    map[string]any{"type": "string", "format": "uuid", "description": "Workspace squad UUID."},
					"member_type": map[string]any{"type": "string", "enum": []string{"agent", "member"}, "description": "Squad member actor type."},
					"member_id":   map[string]any{"type": "string", "format": "uuid", "description": "Agent UUID or workspace member user UUID."},
					"role":        map[string]any{"type": "string", "maxLength": 500, "description": "Optional free-text role or responsibility description in the squad roster (at most 500 characters, for example 'Code reviewer')."},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_squad_member_remove",
			Description: "Remove a member from a workspace squad (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"squad_id", "member_type", "member_id"},
				"properties": map[string]any{
					"squad_id":    map[string]any{"type": "string"},
					"member_type": map[string]any{"type": "string", "enum": []string{"agent", "member"}},
					"member_id":   map[string]any{"type": "string"},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_list",
			Description: "List accessible projects in the workspace.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_get",
			Description: "Get a project by UUID.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"project_id"},
				"properties":           map[string]any{"project_id": map[string]any{"type": "string", "format": "uuid", "description": "Project UUID."}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_create",
			Description: "Create a project in the workspace.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name"},
				"properties": map[string]any{
					"name":        map[string]any{"type": "string", "description": "Project name."},
					"description": map[string]any{"type": "string", "description": "Optional Markdown description."},
					"status":      map[string]any{"type": "string", "enum": []string{"planned", "in_progress", "paused", "completed", "cancelled"}, "description": "Project lifecycle status (defaults to planned)."},
					"folder_id":   map[string]any{"type": []string{"string", "null"}, "description": "Optional project folder UUID, or null for no folder."},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_update",
			Description: "Update a project in the workspace.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"project_id"},
				"properties": map[string]any{
					"project_id":  map[string]any{"type": "string", "format": "uuid", "description": "Project UUID."},
					"name":        map[string]any{"type": "string", "description": "Updated project name."},
					"description": map[string]any{"type": "string", "description": "Updated Markdown description."},
					"status":      map[string]any{"type": "string", "enum": []string{"planned", "in_progress", "paused", "completed", "cancelled"}, "description": "Updated project lifecycle status."},
					"folder_id":   map[string]any{"type": []string{"string", "null"}, "description": "Destination project folder UUID, or null to remove from its folder."},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_progress",
			Description: "Get weekly progress trend (last 26 weeks) and completion forecast for a project.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"project_id"},
				"properties":           map[string]any{"project_id": map[string]any{"type": "string", "format": "uuid", "description": "Project UUID."}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_folder_list",
			Description: "List project folders in the workspace.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_folder_create",
			Description: "Create a project folder (owner or admin only).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name"},
				"properties": map[string]any{
					"name":      map[string]any{"type": "string"},
					"position":  map[string]any{"type": "integer", "minimum": 0},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_folder_update",
			Description: "Rename or reposition a project folder (owner, admin, or folder creator).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"folder_id"},
				"properties": map[string]any{
					"folder_id": map[string]any{"type": "string"},
					"name":      map[string]any{"type": "string"},
					"position":  map[string]any{"type": "integer", "minimum": 0},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_folder_delete",
			Description: "Delete a project folder and move its projects back to no folder (owner, admin, or folder creator).",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"folder_id"},
				"properties":           map[string]any{"folder_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_quick_action_list",
			Description: "List workspace quick actions and the originating member's private quick actions.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_quick_action_create",
			Description: "Create a quick action. Any member can create visibility='private'; workspace-visible actions require owner/admin.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name", "prompt"},
				"properties": map[string]any{
					"name":              map[string]any{"type": "string", "description": "Quick action name."},
					"description":       map[string]any{"type": "string", "description": "Optional short description."},
					"prompt":            map[string]any{"type": "string", "description": "Comment prompt posted when the quick action runs."},
					"target_agent_id":   map[string]any{"type": []string{"string", "null"}, "description": "Optional active agent UUID to mention (mutually exclusive with target_squad_id; workspace-visible actions require a workspace-visible agent)."},
					"target_squad_id":   map[string]any{"type": []string{"string", "null"}, "description": "Optional active squad UUID to mention (mutually exclusive with target_agent_id)."},
					"target_status_key": map[string]any{"type": "string", "description": "Optional workflow status key to move the issue into after posting (inspect status keys with baton_workflow_list / baton_workflow_get or 'baton status list')."},
					"visibility":        map[string]any{"type": "string", "enum": []string{"workspace", "private"}, "description": "Defaults to workspace."},
					"workspace":         wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_quick_action_update",
			Description: "Update a quick action. Members can edit their own private actions; workspace-visible actions require owner/admin.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"quick_action_id"},
				"properties": map[string]any{
					"quick_action_id":   map[string]any{"type": "string", "format": "uuid", "description": "Quick action UUID."},
					"name":              map[string]any{"type": "string", "description": "Updated quick action name."},
					"description":       map[string]any{"type": "string", "description": "Updated short description."},
					"prompt":            map[string]any{"type": "string", "description": "Updated comment prompt."},
					"target_agent_id":   map[string]any{"type": []string{"string", "null"}, "description": "Active agent UUID to mention, or null to clear (mutually exclusive with target_squad_id)."},
					"target_squad_id":   map[string]any{"type": []string{"string", "null"}, "description": "Active squad UUID to mention, or null to clear (mutually exclusive with target_agent_id)."},
					"target_status_key": map[string]any{"type": "string", "description": "Workflow status key to move the issue into (pass '' to clear; inspect status keys with baton_workflow_list or 'baton status list')."},
					"visibility":        map[string]any{"type": "string", "enum": []string{"workspace", "private"}, "description": "Visibility scope."},
					"workspace":         wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_quick_action_delete",
			Description: "Delete a quick action (creator for private actions, owner/admin for workspace actions).",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"quick_action_id"},
				"properties":           map[string]any{"quick_action_id": map[string]any{"type": "string", "format": "uuid", "description": "Quick action UUID."}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_quick_action_run",
			Description: "Run an accessible quick action on an issue.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"quick_action_id", "issue"},
				"properties": map[string]any{
					"quick_action_id": map[string]any{"type": "string", "format": "uuid", "description": "Quick action UUID."},
					"issue":           map[string]any{"type": "string", "description": "Issue identifier (for example BAT-12) or UUID."},
					"workspace":       wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_archive",
			Description: "Archive a project (requires originator to be owner/admin, creator, or project lead). Pauses active autopilots scoped to the project.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"project_id"},
				"properties":           map[string]any{"project_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_restore",
			Description: "Restore an archived project (requires originator to be owner/admin, creator, or project lead). Does not resume paused autopilots.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"project_id"},
				"properties":           map[string]any{"project_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_label_list",
			Description: "List workspace labels.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_label_create",
			Description: "Create a workspace label (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name"},
				"properties": map[string]any{
					"name":        map[string]any{"type": "string", "description": "Label name."},
					"color":       map[string]any{"type": "string", "pattern": "^#[0-9A-Fa-f]{6}$", "description": "Hex color in #RRGGBB format (for example '#22c55e'; required by the server on create)."},
					"description": map[string]any{"type": "string", "description": "Optional label description."},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_label_update",
			Description: "Update a workspace label (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"label_id"},
				"properties": map[string]any{
					"label_id":    map[string]any{"type": "string", "format": "uuid", "description": "Workspace label UUID."},
					"name":        map[string]any{"type": "string", "description": "Updated label name."},
					"color":       map[string]any{"type": "string", "pattern": "^#[0-9A-Fa-f]{6}$", "description": "Updated hex color in #RRGGBB format (for example '#22c55e')."},
					"description": map[string]any{"type": "string", "description": "Updated label description."},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_workflow_list",
			Description: "List workspace workflows.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_workflow_get",
			Description: "Get a workflow and its steps by UUID.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"workflow_id"},
				"properties":           map[string]any{"workflow_id": map[string]any{"type": "string", "format": "uuid", "description": "Workflow UUID."}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_view_list",
			Description: "List saved issue views visible to the originator.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"project_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_view_get",
			Description: "Get a saved issue view by UUID.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"view_id"},
				"properties":           map[string]any{"view_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_view_issues",
			Description: "List issues matching a saved view's filters.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"view_id"},
				"properties":           map[string]any{"view_id": map[string]any{"type": "string"}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_view_create",
			Description: "Create a saved issue view for the originator.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name"},
				"properties": map[string]any{
					"name":       map[string]any{"type": "string", "description": "Saved view name."},
					"layout":     map[string]any{"type": "string", "enum": []string{"list", "board", "swimlane", "table", "gantt"}, "description": "View layout (defaults to list)."},
					"project_id": map[string]any{"type": "string", "format": "uuid", "description": "Optional project UUID to scope the view."},
					"filters":    map[string]any{"type": "object", "description": "Optional saved-view filter object (for example {\"status_keys\":[\"todo\"],\"priority\":\"high\"})."},
					"shared":     map[string]any{"type": "boolean", "description": "When true, share the view with the workspace."},
					"workspace":  wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_view_update",
			Description: "Update a saved issue view owned by the originator.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"view_id"},
				"properties": map[string]any{
					"view_id":   map[string]any{"type": "string", "format": "uuid", "description": "Saved view UUID."},
					"name":      map[string]any{"type": "string", "description": "Updated view name."},
					"layout":    map[string]any{"type": "string", "enum": []string{"list", "board", "swimlane", "table", "gantt"}, "description": "Updated view layout."},
					"filters":   map[string]any{"type": "object", "description": "Replacement saved-view filter object."},
					"shared":    map[string]any{"type": "boolean", "description": "Share or unshare the view with the workspace."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_list",
			Description: "List inbox rows strictly scoped to the originating member. Each row stands for the member's notifications on one issue; items_count says how many.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab":         map[string]any{"type": "string", "enum": []string{"inbox", "snoozed", "archived"}, "description": "Inbox tab to read (defaults to inbox)."},
					"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Maximum rows to return (1 to 200)."},
					"unread_only": map[string]any{"type": "boolean", "description": "When true, return only unread inbox items."},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_count",
			Description: "Get unread inbox count for the originating member.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_read",
			Description: "Mark an inbox row of the originating member as read, covering its issue's notifications in the same tab.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_unread",
			Description: "Mark the latest notification of an inbox row of the originating member as unread.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_archive",
			Description: "Archive an inbox row of the originating member, covering its issue's notifications in the same tab.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_unarchive",
			Description: "Unarchive an archived inbox row of the originating member, covering its issue's archived notifications.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_snooze",
			Description: "Snooze an inbox row of the originating member, covering its issue's notifications in the same tab, until an RFC3339 timestamp or relative duration (e.g. 30m, 3h, 1d, 1w).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"item_id", "until"},
				"properties": map[string]any{
					"item_id":   map[string]any{"type": "string", "format": "uuid", "description": "Inbox item UUID from baton_inbox_list."},
					"until":     map[string]any{"type": "string", "description": "Future RFC 3339 timestamp (for example '2026-12-07T09:00:00Z') or positive relative duration in minutes (m), hours (h), days (d), or weeks (w) such as '30m', '3h', '1d', or '1w' (at most 365 days ahead)."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_unsnooze",
			Description: "Unsnooze a snoozed inbox row of the originating member, covering its issue's snoozed notifications.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_autopilot_list",
			Description: "List workspace autopilots.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_autopilot_get",
			Description: "Get an autopilot by UUID.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"autopilot_id"},
				"properties":           map[string]any{"autopilot_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_autopilot_create",
			Description: "Create a workspace autopilot after showing a concrete preview and receiving user confirmation (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name", "trigger_kind"},
				"properties": map[string]any{
					"name":                       map[string]any{"type": "string", "description": "Autopilot name."},
					"description":                map[string]any{"type": "string", "description": "Optional autopilot description."},
					"execution_mode":             map[string]any{"type": "string", "enum": []string{"create_issue", "run_only"}, "description": "Execution mode: create_issue (default) or run_only (runs inside a dedicated chat with the assigned agent)."},
					"trigger_kind":               map[string]any{"type": "string", "enum": []string{"schedule", "webhook", "event"}, "description": "How the autopilot is triggered."},
					"enabled":                    map[string]any{"type": "boolean", "description": "Whether the autopilot is active (defaults to true)."},
					"cron_expression":            map[string]any{"type": "string", "description": "5-field cron expression 'minute hour day-of-month month day-of-week' (for example '0 9 * * 1-5'); required when trigger_kind is 'schedule'. Validate with baton_autopilot_cron_preview."},
					"timezone":                   map[string]any{"type": "string", "description": "IANA timezone used to evaluate cron_expression (for example 'UTC' or 'Asia/Shanghai'; defaults to 'UTC')."},
					"payload_filter_path":        map[string]any{"type": "string", "description": "Optional dot-separated JSON field path in webhook or event payloads to match before firing (at most 256 bytes, for example 'action' or 'pull_request.state')."},
					"payload_filter_value":       map[string]any{"type": "string", "description": "Expected string value at payload_filter_path for webhook or event triggers (at most 512 bytes, for example 'opened'); non-matching payloads are skipped."},
					"project_id":                 map[string]any{"type": "string", "format": "uuid", "description": "Optional target project UUID."},
					"assignee_type":              map[string]any{"type": "string", "enum": []string{"agent", "squad", "member"}, "description": "Assignee actor type (must be 'agent' when execution_mode is 'run_only')."},
					"assignee_id":                map[string]any{"type": "string", "format": "uuid", "description": "Assignee actor UUID."},
					"issue_title_template":       map[string]any{"type": "string", "description": "Title template for created issues (or prompt header in run_only mode)."},
					"issue_description_template": map[string]any{"type": "string", "description": "Markdown description/prompt template."},
					"workspace":                  wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_autopilot_update",
			Description: "Update an autopilot after user confirmation (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"autopilot_id"},
				"properties": map[string]any{
					"autopilot_id":               map[string]any{"type": "string", "format": "uuid", "description": "Autopilot UUID."},
					"name":                       map[string]any{"type": "string", "description": "Updated autopilot name."},
					"description":                map[string]any{"type": "string", "description": "Updated description."},
					"execution_mode":             map[string]any{"type": "string", "enum": []string{"create_issue", "run_only"}, "description": "Execution mode: create_issue or run_only."},
					"enabled":                    map[string]any{"type": "boolean", "description": "Enable or pause the autopilot."},
					"cron_expression":            map[string]any{"type": "string", "description": "Updated 5-field cron expression (for example '0 9 * * 1-5'). Validate with baton_autopilot_cron_preview."},
					"timezone":                   map[string]any{"type": "string", "description": "Updated IANA timezone name (for example 'UTC' or 'Asia/Shanghai')."},
					"payload_filter_path":        map[string]any{"type": "string", "description": "Updated dot-separated JSON field path in webhook or event payloads (pass '' to clear)."},
					"payload_filter_value":       map[string]any{"type": "string", "description": "Expected string value at payload_filter_path for webhook or event triggers (pass '' to clear)."},
					"project_id":                 map[string]any{"type": []string{"string", "null"}, "description": "Target project UUID, or null to clear."},
					"assignee_type":              map[string]any{"type": "string", "enum": []string{"", "agent", "squad", "member"}, "description": "Assignee actor type (pass '' with assignee_id: null to clear)."},
					"assignee_id":                map[string]any{"type": []string{"string", "null"}, "description": "Assignee actor UUID, or null to clear."},
					"issue_title_template":       map[string]any{"type": "string", "description": "Updated issue title template."},
					"issue_description_template": map[string]any{"type": "string", "description": "Updated issue description/prompt template."},
					"workspace":                  wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_autopilot_trigger",
			Description: "Manually trigger an autopilot run (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"autopilot_id"},
				"properties":           map[string]any{"autopilot_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_autopilot_runs",
			Description: "List recent runs for an autopilot.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"autopilot_id"},
				"properties":           map[string]any{"autopilot_id": map[string]any{"type": "string"}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_autopilot_cron_preview",
			Description: "Validate a 5-field cron expression and preview its next 5 firing times in an IANA timezone.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"expr"},
				"properties": map[string]any{
					"expr":      map[string]any{"type": "string", "description": "5-field cron expression."},
					"timezone":  map[string]any{"type": "string", "description": "IANA timezone (e.g. Asia/Shanghai)."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_get_workspace",
			Description: "Get current workspace metadata (id, name, slug, issue_prefix) and caller/originator role.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_list_members",
			Description: "List workspace members with user_id, name, and role.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_search",
			Description: "Search across workspace issues, comments, docs, chats, and projects.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query":     map[string]any{"type": "string", "description": "Search text."},
					"category":  map[string]any{"type": "string", "enum": []string{"all", "issue", "comment", "doc", "chat", "project"}, "description": "Restrict results to one kind (default all)."},
					"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "Maximum number of results."},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_list_issue_children",
			Description: "List direct child sub-issues of an issue.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"issue"},
				"properties":           map[string]any{"issue": map[string]any{"type": "string", "description": "Issue identifier (for example BAT-12) or UUID."}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_list_issue_pull_requests",
			Description: "List pull requests linked to an issue.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"issue"},
				"properties":           map[string]any{"issue": map[string]any{"type": "string", "description": "Issue identifier (for example BAT-12) or UUID."}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_batch_update_issues",
			Description: "Batch-update status, priority, assignee, project, or labels across up to 100 issues (accepts identifiers or UUIDs).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issues"},
				"properties": map[string]any{
					"issues":         map[string]any{"type": "array", "minItems": 1, "maxItems": 100, "items": map[string]any{"type": "string"}, "description": "1 to 100 issue identifiers (for example BAT-12) or UUIDs."},
					"status_key":     map[string]any{"type": "string", "description": "Target workflow status key (list valid keys with baton_workflow_list / baton_workflow_get or 'baton status list')."},
					"priority":       map[string]any{"type": "string", "enum": []string{"urgent", "high", "medium", "low", "none"}, "description": "Target issue priority."},
					"assignee_type":  map[string]any{"type": "string", "enum": []string{"member", "agent", "squad"}, "description": "Assignee actor type when setting assignee_id."},
					"assignee_id":    map[string]any{"type": "string", "format": "uuid", "description": "Assignee actor UUID."},
					"clear_assignee": map[string]any{"type": "boolean", "description": "Set true to clear the assignee on all target issues."},
					"project_id":     map[string]any{"type": "string", "format": "uuid", "description": "Target project UUID."},
					"clear_project":  map[string]any{"type": "boolean", "description": "Set true to remove all target issues from their project."},
					"add_label_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}, "description": "Label UUIDs (from baton_label_list) to attach."},
					"workspace":      wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_copy_agent",
			Description: "Copy an existing agent's portable non-secret configuration (and optionally its bound skills) into a new agent (admin or admin-originated Chief).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"source_agent_id", "name"},
				"properties": map[string]any{
					"source_agent_id": map[string]any{"type": "string", "format": "uuid", "description": "Source agent UUID to copy."},
					"name":            map[string]any{"type": "string", "description": "Display name for the new agent."},
					"description":     map[string]any{"type": "string", "description": "Optional override description."},
					"instructions":    map[string]any{"type": "string", "description": "Optional override system instructions."},
					"runtime_id":      map[string]any{"type": "string", "description": "Optional override runtime UUID (from baton_list_runtimes), or 'none' to leave unbound."},
					"model":           map[string]any{"type": "string", "description": "Optional override model ID."},
					"thinking_level":  map[string]any{"type": "string", "enum": []string{"", "off", "minimal", "low", "medium", "high", "xhigh", "max"}, "description": "Optional override reasoning effort level (pass '' for runtime default)."},
					"max_concurrency": map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "description": "Optional override max concurrent runs (1 to 50)."},
					"visibility":      map[string]any{"type": "string", "enum": []string{"workspace", "members", "private"}, "description": "Optional override visibility scope."},
					"shared_user_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}, "description": "Member user UUIDs when visibility is 'members'."},
					"copy_skills":     map[string]any{"type": "boolean", "description": "Defaults to true."},
					"workspace":       wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_activities",
			Description: "List recent issue activities within a project.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"project_id"},
				"properties":           map[string]any{"project_id": map[string]any{"type": "string", "format": "uuid", "description": "Project UUID."}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_resource_list",
			Description: "List repositories and local directories attached to a project.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"project_id"},
				"properties":           map[string]any{"project_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_resource_add",
			Description: "Attach a repository or local directory resource to a project.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"project_id", "kind", "ref"},
				"properties": map[string]any{
					"project_id": map[string]any{"type": "string"},
					"kind":       map[string]any{"type": "string", "enum": []string{"repository", "local_directory"}},
					"label":      map[string]any{"type": "string"},
					"ref":        map[string]any{"type": "object"},
					"workspace":  wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_resource_update",
			Description: "Update a project resource's label, position, or mutable ref fields.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"project_id", "resource_id"},
				"properties": map[string]any{
					"project_id":  map[string]any{"type": "string"},
					"resource_id": map[string]any{"type": "string"},
					"label":       map[string]any{"type": "string"},
					"position":    map[string]any{"type": "integer", "minimum": 0},
					"ref":         map[string]any{"type": "object"},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_resource_remove",
			Description: "Detach a resource from a project.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"project_id", "resource_id"},
				"properties":           map[string]any{"project_id": map[string]any{"type": "string"}, "resource_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_workflow_preview",
			Description: "Preview status remapping required to switch a project's workflow.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"project_id"},
				"properties": map[string]any{
					"project_id":  map[string]any{"type": "string"},
					"workflow_id": map[string]any{"type": []string{"string", "null"}, "description": "Target workflow UUID, or null/omitted for default workflow."},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_project_workflow_set",
			Description: "Switch a project's workflow (with optional status remap map).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"project_id"},
				"properties": map[string]any{
					"project_id":  map[string]any{"type": "string", "format": "uuid", "description": "Project UUID."},
					"workflow_id": map[string]any{"type": []string{"string", "null"}, "description": "Target workflow UUID, or null/omitted for default workflow."},
					"remap":       map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Optional map from current status_key to target workflow status_key (for example {\"in_review\":\"in_progress\"}) for issues whose current status is absent from the target workflow; call baton_project_workflow_preview first to inspect required remappings."},
					"workspace":   wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_wakeup_update",
			Description: "Reschedule, edit prompt, or immediately trigger a pending wakeup. Agent runs may only update wakeups created by their own agent on their bound target.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"wakeup_id"},
				"properties": map[string]any{
					"wakeup_id":     map[string]any{"type": "string", "format": "uuid", "description": "Pending wakeup UUID to update."},
					"prompt":        map[string]any{"type": "string", "description": "Updated non-empty prompt text delivered when the wakeup fires."},
					"delay_minutes": map[string]any{"type": "integer", "minimum": 1, "description": "Reschedule to N minutes from now (positive integer in minutes)."},
					"fire_at":       map[string]any{"type": "string", "format": "date-time", "description": "Reschedule to an RFC 3339 timestamp (for example '2026-12-07T09:00:00Z')."},
					"wake_now":      map[string]any{"type": "boolean", "description": "When true, trigger the pending wakeup immediately."},
					"workspace":     wsProp,
				},
				"additionalProperties": false,
			},
		},
	}
}

func isChiefOpsReadOnlyMCPTool(name string) bool {
	switch name {
	case "baton_chat_history", "baton_wakeup_checkin", "baton_wakeup_update", "baton_list_issue_runs", "baton_get_run", "baton_get_issue_usage",
		"baton_list_issue_children", "baton_list_issue_pull_requests", "baton_list_members", "baton_search",
		"baton_get_agent", "baton_project_list", "baton_project_get", "baton_project_progress",
		"baton_project_activities", "baton_project_folder_list",
		"baton_label_list", "baton_workflow_list", "baton_workflow_get":
		return true
	default:
		return false
	}
}

func isChiefOpsIssueRunMCPTool(name string, hasWakeup bool) bool {
	if name == "baton_wakeup_checkin" {
		return hasWakeup
	}
	switch name {
	case "baton_edit_issue_description", "baton_delete_issue", "baton_resolve_comment",
		"baton_list_issue_runs", "baton_get_issue_usage", "baton_react_issue",
		"baton_get_run", "baton_get_agent",
		"baton_project_list", "baton_project_get", "baton_project_progress",
		"baton_project_activities", "baton_project_folder_list",
		"baton_label_list", "baton_workflow_list", "baton_workflow_get",
		"baton_list_members", "baton_search",
		"baton_list_issue_children", "baton_list_issue_pull_requests",
		"baton_wakeup_update":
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
	case "baton_edit_issue_description":
		return s.callEditIssueDescription(ctx, raw), true
	case "baton_delete_issue":
		return s.callDeleteIssue(ctx, raw), true
	case "baton_mark_duplicate":
		return s.callMarkDuplicate(ctx, raw), true
	case "baton_resolve_comment":
		return s.callResolveComment(ctx, raw), true
	case "baton_list_issue_runs":
		return s.callListIssueRuns(ctx, raw), true
	case "baton_get_issue_usage":
		return s.callGetIssueUsage(ctx, raw), true
	case "baton_react_issue":
		return s.callReactIssue(ctx, raw), true
	case "baton_manage_issue_subscriber":
		return s.callManageIssueSubscriber(ctx, raw), true
	case "baton_cancel_run":
		return s.callRunAction(ctx, raw, "cancel"), true
	case "baton_rerun_run":
		return s.callRunAction(ctx, raw, "retry"), true
	case "baton_get_run":
		return s.callGetRun(ctx, raw), true
	case "baton_get_agent":
		return s.callSimpleResourceGet(ctx, raw, "agent_id", "/api/agents/"), true
	case "baton_update_agent":
		return s.callUpdateAgent(ctx, raw), true
	case "baton_archive_agent":
		return s.callAgentArchiveAction(ctx, raw, "archive"), true
	case "baton_restore_agent":
		return s.callAgentArchiveAction(ctx, raw, "restore"), true
	case "baton_agent_skills_list":
		return s.callAgentSkillsList(ctx, raw), true
	case "baton_agent_skills_set":
		return s.callAgentSkillsSet(ctx, raw), true
	case "baton_app_list":
		return s.callSimpleList(ctx, raw, "/api/apps"), true
	case "baton_app_grant":
		return s.callAppGrant(ctx, raw), true
	case "baton_skill_list":
		return s.callSimpleList(ctx, raw, "/api/skills"), true
	case "baton_skill_get":
		return s.callSimpleResourceGet(ctx, raw, "skill_id", "/api/skills/"), true
	case "baton_skill_create":
		return s.callSkillCreate(ctx, raw), true
	case "baton_skill_update":
		return s.callSkillUpdate(ctx, raw), true
	case "baton_skill_search":
		return s.callSkillSearch(ctx, raw), true
	case "baton_squad_create":
		return s.callSquadCreate(ctx, raw), true
	case "baton_squad_update":
		return s.callSquadUpdate(ctx, raw), true
	case "baton_squad_archive":
		return s.callSquadArchive(ctx, raw), true
	case "baton_squad_member_add":
		return s.callSquadMemberMutate(ctx, raw, "add"), true
	case "baton_squad_member_remove":
		return s.callSquadMemberMutate(ctx, raw, "remove"), true
	case "baton_project_list":
		return s.callSimpleList(ctx, raw, "/api/projects"), true
	case "baton_project_get":
		return s.callSimpleResourceGet(ctx, raw, "project_id", "/api/projects/"), true
	case "baton_project_create":
		return s.callProjectCreate(ctx, raw), true
	case "baton_project_update":
		return s.callProjectUpdate(ctx, raw), true
	case "baton_project_archive":
		return s.callProjectArchiveAction(ctx, raw, "archive"), true
	case "baton_project_restore":
		return s.callProjectArchiveAction(ctx, raw, "restore"), true
	case "baton_project_progress":
		return s.callProjectSubResourceGet(ctx, raw, "/progress"), true
	case "baton_project_folder_list":
		return s.callSimpleList(ctx, raw, projectFoldersPath), true
	case "baton_project_folder_create":
		return s.callProjectFolderCreate(ctx, raw), true
	case "baton_project_folder_update":
		return s.callProjectFolderUpdate(ctx, raw), true
	case "baton_project_folder_delete":
		return s.callProjectFolderDelete(ctx, raw), true
	case "baton_quick_action_list":
		return s.callSimpleList(ctx, raw, quickActionsPath), true
	case "baton_quick_action_create":
		return s.callQuickActionCreate(ctx, raw), true
	case "baton_quick_action_update":
		return s.callQuickActionUpdate(ctx, raw), true
	case "baton_quick_action_delete":
		return s.callQuickActionDelete(ctx, raw), true
	case "baton_quick_action_run":
		return s.callQuickActionRun(ctx, raw), true
	case "baton_label_list":
		return s.callSimpleList(ctx, raw, "/api/labels"), true
	case "baton_label_create":
		return s.callLabelCreate(ctx, raw), true
	case "baton_label_update":
		return s.callLabelUpdate(ctx, raw), true
	case "baton_workflow_list":
		return s.callSimpleList(ctx, raw, "/api/workflows"), true
	case "baton_workflow_get":
		return s.callSimpleResourceGet(ctx, raw, "workflow_id", "/api/workflows/"), true
	case "baton_view_list":
		return s.callViewList(ctx, raw), true
	case "baton_view_get":
		return s.callSimpleResourceGet(ctx, raw, "view_id", "/api/issue-views/"), true
	case "baton_view_issues":
		return s.callViewIssues(ctx, raw), true
	case "baton_view_create":
		return s.callViewCreate(ctx, raw), true
	case "baton_view_update":
		return s.callViewUpdate(ctx, raw), true
	case "baton_inbox_list":
		return s.callInboxList(ctx, raw), true
	case "baton_inbox_count":
		return s.callSimpleList(ctx, raw, "/api/inbox/count"), true
	case "baton_inbox_read":
		return s.callInboxItemAction(ctx, raw, "read"), true
	case "baton_inbox_unread":
		return s.callInboxItemAction(ctx, raw, "unread"), true
	case "baton_inbox_archive":
		return s.callInboxItemAction(ctx, raw, "archive"), true
	case "baton_inbox_unarchive":
		return s.callInboxItemAction(ctx, raw, "unarchive"), true
	case "baton_inbox_snooze":
		return s.callInboxSnooze(ctx, raw), true
	case "baton_inbox_unsnooze":
		return s.callInboxItemAction(ctx, raw, "unsnooze"), true
	case "baton_autopilot_list":
		return s.callSimpleList(ctx, raw, "/api/autopilots"), true
	case "baton_autopilot_get":
		return s.callSimpleResourceGet(ctx, raw, "autopilot_id", "/api/autopilots/"), true
	case "baton_autopilot_create":
		return s.callAutopilotCreate(ctx, raw), true
	case "baton_autopilot_update":
		return s.callAutopilotUpdate(ctx, raw), true
	case "baton_autopilot_trigger":
		return s.callAutopilotTrigger(ctx, raw), true
	case "baton_autopilot_runs":
		return s.callAutopilotRuns(ctx, raw), true
	case "baton_autopilot_cron_preview":
		return s.callAutopilotCronPreview(ctx, raw), true
	case "baton_get_workspace":
		return s.callSimpleList(ctx, raw, "/api/workspace"), true
	case "baton_list_members":
		return s.callSimpleList(ctx, raw, "/api/members"), true
	case "baton_search":
		return s.callWorkspaceSearch(ctx, raw), true
	case "baton_list_issue_children":
		return s.callIssueSubResource(ctx, raw, "/children"), true
	case "baton_list_issue_pull_requests":
		return s.callIssueSubResource(ctx, raw, "/pull-requests"), true
	case "baton_batch_update_issues":
		return s.callBatchUpdateIssues(ctx, raw), true
	case "baton_copy_agent":
		return s.callCopyAgent(ctx, raw), true
	case "baton_project_activities":
		return s.callProjectSubResourceGet(ctx, raw, "/activities"), true
	case "baton_project_resource_list":
		return s.callProjectSubResourceGet(ctx, raw, "/resources"), true
	case "baton_project_resource_add":
		return s.callProjectResourceAdd(ctx, raw), true
	case "baton_project_resource_update":
		return s.callProjectResourceUpdate(ctx, raw), true
	case "baton_project_resource_remove":
		return s.callProjectResourceRemove(ctx, raw), true
	case "baton_project_workflow_preview":
		return s.callProjectWorkflowPreview(ctx, raw), true
	case "baton_project_workflow_set":
		return s.callProjectWorkflowSet(ctx, raw), true
	case "baton_wakeup_update":
		return s.callWakeupUpdate(ctx, raw), true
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

func (s *mcpStdioServer) callEditIssueDescription(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		OldText   string `json:"old_text"`
		NewText   string `json:"new_text"`
		Revision  *int32 `json:"revision"`
		DescRev   *int32 `json:"description_revision"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Issue) == "" || args.OldText == "" {
		return toolErrorResult(usageError("issue and old_text are required"))
	}
	payload := map[string]any{"old_text": args.OldText, "new_text": args.NewText}
	if args.Revision != nil {
		payload["revision"] = *args.Revision
	}
	if args.DescRev != nil {
		payload["description_revision"] = *args.DescRev
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPatch, issuePath(strings.TrimSpace(args.Issue))+"/description", payload)
}

func (s *mcpStdioServer) callDeleteIssue(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	if err := client.Do(ctx, http.MethodDelete, issuePath(ref), nil, nil); err != nil {
		return toolErrorResult(err)
	}
	out, _ := json.Marshal(map[string]any{"deleted": true, "issue": ref})
	return toolSuccessResult(out)
}

func (s *mcpStdioServer) callMarkDuplicate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue       string  `json:"issue"`
		DuplicateOf *string `json:"duplicate_of"`
		Workspace   string  `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	var dup any
	if args.DuplicateOf != nil && strings.TrimSpace(*args.DuplicateOf) != "" {
		dup = strings.TrimSpace(*args.DuplicateOf)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, issuePath(ref)+"/duplicate", map[string]any{"duplicate_of": dup})
}

func (s *mcpStdioServer) callResolveComment(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		CommentID string `json:"comment_id"`
		Resolved  *bool  `json:"resolved"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Issue) == "" || strings.TrimSpace(args.CommentID) == "" {
		return toolErrorResult(usageError("issue and comment_id are required"))
	}
	resolved := true
	if args.Resolved != nil {
		resolved = *args.Resolved
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPatch, issuePath(strings.TrimSpace(args.Issue))+"/comments/"+url.PathEscape(strings.TrimSpace(args.CommentID))+"/resolve", map[string]any{"resolved": resolved})
}

func (s *mcpStdioServer) callListIssueRuns(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue              string `json:"issue"`
		Status             string `json:"status"`
		Limit              int    `json:"limit"`
		IncludeDescendants bool   `json:"include_descendants"`
		Workspace          string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Issue) == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	q := url.Values{}
	if strings.TrimSpace(args.Status) != "" {
		q.Set("status", strings.TrimSpace(args.Status))
	}
	if args.Limit > 0 {
		q.Set("limit", strconv.Itoa(args.Limit))
	}
	if args.IncludeDescendants {
		q.Set("include_descendants", "true")
	}
	path := issuePath(strings.TrimSpace(args.Issue)) + "/runs"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
}

func (s *mcpStdioServer) callGetIssueUsage(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue              string `json:"issue"`
		IncludeDescendants bool   `json:"include_descendants"`
		Workspace          string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Issue) == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	path := issuePath(strings.TrimSpace(args.Issue)) + "/usage"
	if args.IncludeDescendants {
		path += "?include_descendants=true"
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
}

func (s *mcpStdioServer) callReactIssue(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		Emoji     string `json:"emoji"`
		Remove    bool   `json:"remove"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	emoji := strings.TrimSpace(args.Emoji)
	if ref == "" || emoji == "" {
		return toolErrorResult(usageError("issue and emoji are required"))
	}
	if args.Remove {
		return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodDelete, issuePath(ref)+"/reactions/"+url.PathEscape(emoji), nil)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, issuePath(ref)+"/reactions", map[string]any{"emoji": emoji})
}

func (s *mcpStdioServer) callManageIssueSubscriber(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issue      string `json:"issue"`
		UserID     string `json:"user_id"`
		Subscribed *bool  `json:"subscribed"`
		Workspace  string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ref := strings.TrimSpace(args.Issue)
	if ref == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	userID, err := uuid.Parse(strings.TrimSpace(args.UserID))
	if err != nil || userID == uuid.Nil {
		return toolErrorResult(usageError("user_id must be a valid UUID"))
	}
	if args.Subscribed == nil {
		return toolErrorResult(usageError("subscribed is required"))
	}
	method := http.MethodDelete
	if *args.Subscribed {
		method = http.MethodPut
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, method, issuePath(ref)+"/subscribers/"+url.PathEscape(userID.String()), nil)
}

func (s *mcpStdioServer) callRunAction(ctx context.Context, raw json.RawMessage, suffix string) mcpCallToolResult {
	var args struct {
		RunID     string `json:"run_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if _, err := uuid.Parse(strings.TrimSpace(args.RunID)); err != nil {
		return toolErrorResult(usageError("run_id must be a valid UUID"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, "/api/runs/"+url.PathEscape(strings.TrimSpace(args.RunID))+"/"+suffix, nil)
}

func (s *mcpStdioServer) callGetRun(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		RunID     string `json:"run_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if _, err := uuid.Parse(strings.TrimSpace(args.RunID)); err != nil {
		return toolErrorResult(usageError("run_id must be a valid UUID"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, "/api/runs/"+url.PathEscape(strings.TrimSpace(args.RunID)), nil)
}

func (s *mcpStdioServer) callSimpleList(ctx context.Context, raw json.RawMessage, path string) mcpCallToolResult {
	var args struct {
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
}

func (s *mcpStdioServer) callSimpleResourceGet(ctx context.Context, raw json.RawMessage, field, prefix string) mcpCallToolResult {
	var fields map[string]any
	if err := decodeToolArgs(raw, &fields); err != nil {
		return toolErrorResult(err)
	}
	id, _ := fields[field].(string)
	ws, _ := fields["workspace"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError(field + " is required"))
	}
	return s.callWorkspaceJSON(ctx, ws, http.MethodGet, prefix+url.PathEscape(strings.TrimSpace(id)), nil)
}

func (s *mcpStdioServer) callUpdateAgent(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, _ := args["agent_id"].(string)
	ws, _ := args["workspace"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError("agent_id is required"))
	}
	delete(args, "agent_id")
	delete(args, "workspace")
	if rtRaw, ok := args["runtime_id"].(string); ok {
		parsed, err := parseRuntimeIDFlag(rtRaw)
		if err != nil {
			return toolErrorResult(usageError("runtime_id must be a runtime UUID or none"))
		}
		args["runtime_id"] = parsed
	}
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, agentPath(strings.TrimSpace(id)), args)
}

func (s *mcpStdioServer) callAgentArchiveAction(ctx context.Context, raw json.RawMessage, suffix string) mcpCallToolResult {
	var args struct {
		AgentID   string `json:"agent_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.AgentID) == "" {
		return toolErrorResult(usageError("agent_id is required"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, agentPath(strings.TrimSpace(args.AgentID))+"/"+suffix, nil)
}

func (s *mcpStdioServer) callAgentSkillsList(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		AgentID   string `json:"agent_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.AgentID) == "" {
		return toolErrorResult(usageError("agent_id is required"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, agentPath(strings.TrimSpace(args.AgentID))+"/skills", nil)
}

func (s *mcpStdioServer) callAgentSkillsSet(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		AgentID   string   `json:"agent_id"`
		SkillIDs  []string `json:"skill_ids"`
		Workspace string   `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.AgentID) == "" {
		return toolErrorResult(usageError("agent_id is required"))
	}
	target := make(map[string]struct{}, len(args.SkillIDs))
	for _, idStr := range args.SkillIDs {
		id, err := uuid.Parse(strings.TrimSpace(idStr))
		if err != nil || id == uuid.Nil {
			return toolErrorResult(usageError("skill_ids must contain valid UUIDs"))
		}
		target[id.String()] = struct{}{}
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	out, err := setAgentSkills(ctx, client, strings.TrimSpace(args.AgentID), target)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(out)
}

func (s *mcpStdioServer) callSkillCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Content     string `json:"content"`
		Workspace   string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Name) == "" {
		return toolErrorResult(usageError("name is required"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, "/api/skills", map[string]any{
		"name": args.Name, "description": args.Description, "content": args.Content,
	})
}

func (s *mcpStdioServer) callSkillUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, _ := args["skill_id"].(string)
	ws, _ := args["workspace"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError("skill_id is required"))
	}
	delete(args, "skill_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, "/api/skills/"+url.PathEscape(strings.TrimSpace(id)), args)
}

func (s *mcpStdioServer) callSkillSearch(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Query     string `json:"query"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	q := strings.ToLower(strings.TrimSpace(args.Query))
	if q == "" {
		return toolErrorResult(usageError("query is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	var res struct {
		Skills []map[string]any `json:"skills"`
	}
	if err := client.Do(ctx, http.MethodGet, "/api/skills", nil, &res); err != nil {
		return toolErrorResult(err)
	}
	matched := make([]map[string]any, 0)
	for _, sk := range res.Skills {
		name, _ := sk["name"].(string)
		desc, _ := sk["description"].(string)
		if strings.Contains(strings.ToLower(name), q) || strings.Contains(strings.ToLower(desc), q) {
			matched = append(matched, sk)
		}
	}
	out, _ := json.Marshal(map[string]any{"skills": matched})
	return toolSuccessResult(out)
}

func (s *mcpStdioServer) callSquadCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ws, _ := args["workspace"].(string)
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPost, squadsPath, args)
}

func (s *mcpStdioServer) callSquadUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, _ := args["squad_id"].(string)
	ws, _ := args["workspace"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError("squad_id is required"))
	}
	delete(args, "squad_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, squadPath(strings.TrimSpace(id)), args)
}

func (s *mcpStdioServer) callSquadArchive(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		SquadID   string `json:"squad_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.SquadID) == "" {
		return toolErrorResult(usageError("squad_id is required"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, squadPath(strings.TrimSpace(args.SquadID))+"/archive", nil)
}

func (s *mcpStdioServer) callSquadMemberMutate(ctx context.Context, raw json.RawMessage, action string) mcpCallToolResult {
	var args struct {
		SquadID    string `json:"squad_id"`
		MemberType string `json:"member_type"`
		MemberID   string `json:"member_id"`
		Role       string `json:"role"`
		Workspace  string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.SquadID) == "" {
		return toolErrorResult(usageError("squad_id is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	out, err := mutateSquadMembers(ctx, client, strings.TrimSpace(args.SquadID), action, args.MemberType, args.MemberID, args.Role)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(out)
}

func (s *mcpStdioServer) callProjectCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ws, _ := args["workspace"].(string)
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPost, "/api/projects", args)
}

func (s *mcpStdioServer) callProjectUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, _ := args["project_id"].(string)
	ws, _ := args["workspace"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError("project_id is required"))
	}
	delete(args, "project_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, "/api/projects/"+url.PathEscape(strings.TrimSpace(id)), args)
}

func (s *mcpStdioServer) callProjectArchiveAction(ctx context.Context, raw json.RawMessage, suffix string) mcpCallToolResult {
	var args struct {
		ProjectID string `json:"project_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.ProjectID) == "" {
		return toolErrorResult(usageError("project_id is required"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, projectPath(strings.TrimSpace(args.ProjectID))+"/"+suffix, nil)
}

func (s *mcpStdioServer) callLabelCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ws, _ := args["workspace"].(string)
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPost, "/api/labels", args)
}

func (s *mcpStdioServer) callLabelUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, _ := args["label_id"].(string)
	ws, _ := args["workspace"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError("label_id is required"))
	}
	delete(args, "label_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, "/api/labels/"+url.PathEscape(strings.TrimSpace(id)), args)
}

func (s *mcpStdioServer) callViewList(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		ProjectID string `json:"project_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	path := "/api/issue-views"
	if strings.TrimSpace(args.ProjectID) != "" {
		path += "?project_id=" + url.QueryEscape(strings.TrimSpace(args.ProjectID))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
}

func (s *mcpStdioServer) callViewIssues(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		ViewID    string `json:"view_id"`
		Limit     int    `json:"limit"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.ViewID) == "" {
		return toolErrorResult(usageError("view_id is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	out, err := fetchViewIssues(ctx, client, strings.TrimSpace(args.ViewID), args.Limit)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(out)
}

func (s *mcpStdioServer) callViewCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ws, _ := args["workspace"].(string)
	delete(args, "workspace")
	if _, ok := args["layout"]; !ok {
		args["layout"] = "list"
	}
	if _, ok := args["filters"]; !ok {
		args["filters"] = map[string]any{}
	}
	return s.callWorkspaceJSON(ctx, ws, http.MethodPost, "/api/issue-views", args)
}

func (s *mcpStdioServer) callViewUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, _ := args["view_id"].(string)
	ws, _ := args["workspace"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError("view_id is required"))
	}
	delete(args, "view_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, "/api/issue-views/"+url.PathEscape(strings.TrimSpace(id)), args)
}

func (s *mcpStdioServer) callInboxList(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Tab        string `json:"tab"`
		Limit      int    `json:"limit"`
		UnreadOnly bool   `json:"unread_only"`
		Workspace  string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	q := url.Values{}
	if strings.TrimSpace(args.Tab) != "" {
		q.Set("tab", strings.TrimSpace(args.Tab))
	}
	if args.Limit > 0 {
		q.Set("limit", strconv.Itoa(args.Limit))
	} else if args.UnreadOnly {
		q.Set("limit", "200")
	}
	path := "/api/inbox"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	var res json.RawMessage
	if err := client.Do(ctx, http.MethodGet, path, nil, &res); err != nil {
		return toolErrorResult(err)
	}
	if args.UnreadOnly {
		filtered, err := filterUnreadInboxJSON(res)
		if err != nil {
			return toolErrorResult(err)
		}
		res = filtered
	}
	return toolSuccessResult(res)
}

func (s *mcpStdioServer) callInboxItemAction(ctx context.Context, raw json.RawMessage, suffix string) mcpCallToolResult {
	var args struct {
		ItemID    string `json:"item_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.ItemID) == "" {
		return toolErrorResult(usageError("item_id is required"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, "/api/inbox/"+url.PathEscape(strings.TrimSpace(args.ItemID))+"/"+suffix, nil)
}

func (s *mcpStdioServer) callInboxSnooze(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		ItemID    string `json:"item_id"`
		Until     string `json:"until"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.ItemID) == "" || strings.TrimSpace(args.Until) == "" {
		return toolErrorResult(usageError("item_id and until are required"))
	}
	now := time.Now
	if s.deps.Now != nil {
		now = s.deps.Now
	}
	untilRFC3339, err := parseSnoozeUntil(args.Until, now())
	if err != nil {
		return toolErrorResult(err)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, "/api/inbox/"+url.PathEscape(strings.TrimSpace(args.ItemID))+"/snooze", map[string]any{"until": untilRFC3339})
}

func (s *mcpStdioServer) callAutopilotCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ws, _ := args["workspace"].(string)
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPost, "/api/autopilots", args)
}

func (s *mcpStdioServer) callAutopilotUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, _ := args["autopilot_id"].(string)
	ws, _ := args["workspace"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError("autopilot_id is required"))
	}
	delete(args, "autopilot_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, "/api/autopilots/"+url.PathEscape(strings.TrimSpace(id)), args)
}

func (s *mcpStdioServer) callAutopilotTrigger(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		AutopilotID string `json:"autopilot_id"`
		Workspace   string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.AutopilotID) == "" {
		return toolErrorResult(usageError("autopilot_id is required"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, "/api/autopilots/"+url.PathEscape(strings.TrimSpace(args.AutopilotID))+"/trigger", map[string]any{})
}

func (s *mcpStdioServer) callAutopilotRuns(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		AutopilotID string `json:"autopilot_id"`
		Limit       int    `json:"limit"`
		Workspace   string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.AutopilotID) == "" {
		return toolErrorResult(usageError("autopilot_id is required"))
	}
	path := "/api/autopilots/" + url.PathEscape(strings.TrimSpace(args.AutopilotID)) + "/runs"
	if args.Limit > 0 {
		path += "?limit=" + strconv.Itoa(args.Limit)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
}

func (s *mcpStdioServer) callAutopilotCronPreview(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Expr      string `json:"expr"`
		Timezone  string `json:"timezone"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Expr) == "" {
		return toolErrorResult(usageError("expr is required"))
	}
	q := url.Values{}
	q.Set("expr", strings.TrimSpace(args.Expr))
	if strings.TrimSpace(args.Timezone) != "" {
		q.Set("tz", strings.TrimSpace(args.Timezone))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, "/api/autopilots/cron-preview?"+q.Encode(), nil)
}

func (s *mcpStdioServer) callWorkspaceSearch(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Query     string `json:"query"`
		Category  string `json:"category"`
		Limit     int    `json:"limit"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Query) == "" {
		return toolErrorResult(usageError("query is required"))
	}
	q := url.Values{}
	q.Set("q", strings.TrimSpace(args.Query))
	if strings.TrimSpace(args.Category) != "" {
		q.Set("category", strings.TrimSpace(args.Category))
	}
	if args.Limit > 0 {
		q.Set("limit", strconv.Itoa(args.Limit))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, "/api/search?"+q.Encode(), nil)
}

func (s *mcpStdioServer) callIssueSubResource(ctx context.Context, raw json.RawMessage, suffix string) mcpCallToolResult {
	var args struct {
		Issue     string `json:"issue"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.Issue) == "" {
		return toolErrorResult(usageError("issue is required"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, issuePath(strings.TrimSpace(args.Issue))+suffix, nil)
}

func (s *mcpStdioServer) callBatchUpdateIssues(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		Issues        []string `json:"issues"`
		StatusKey     *string  `json:"status_key"`
		Priority      *string  `json:"priority"`
		AssigneeType  *string  `json:"assignee_type"`
		AssigneeID    *string  `json:"assignee_id"`
		ClearAssignee bool     `json:"clear_assignee"`
		ProjectID     *string  `json:"project_id"`
		ClearProject  bool     `json:"clear_project"`
		AddLabelIDs   []string `json:"add_label_ids"`
		Workspace     string   `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if len(args.Issues) < 1 || len(args.Issues) > 100 {
		return toolErrorResult(usageError("issues must contain 1 to 100 identifiers or UUIDs"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	ids, err := resolveIssueUUIDs(ctx, client, args.Issues)
	if err != nil {
		return toolErrorResult(err)
	}
	payload := map[string]any{
		"action":    "update",
		"issue_ids": ids,
	}
	if args.StatusKey != nil {
		payload["status_key"] = *args.StatusKey
	}
	if args.Priority != nil {
		payload["priority"] = *args.Priority
	}
	if args.ClearAssignee {
		payload["clear_assignee"] = true
	} else if args.AssigneeType != nil || args.AssigneeID != nil {
		if args.AssigneeType != nil {
			payload["assignee_type"] = *args.AssigneeType
		}
		if args.AssigneeID != nil {
			payload["assignee_id"] = *args.AssigneeID
		}
	}
	if args.ClearProject {
		payload["clear_project"] = true
	} else if args.ProjectID != nil {
		payload["project_id"] = *args.ProjectID
	}
	if len(args.AddLabelIDs) > 0 {
		payload["add_label_ids"] = args.AddLabelIDs
	}
	var out json.RawMessage
	if err := client.Do(ctx, http.MethodPost, issuesPath+"/batch", payload, &out); err != nil {
		return toolErrorResult(err)
	}
	res := toolSuccessResult(out)
	if summary, ok := formatBatchUpdateSummary(out, redactTokens); ok && len(res.Content) > 0 {
		res.Content[0].Text = strings.TrimRight(summary, "\n") + "\n\n" + res.Content[0].Text
	}
	return res
}

func (s *mcpStdioServer) callCopyAgent(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		SourceAgentID  string  `json:"source_agent_id"`
		Name           string  `json:"name"`
		Description    *string `json:"description"`
		Instructions   *string `json:"instructions"`
		RuntimeID      *string `json:"runtime_id"`
		Model          *string `json:"model"`
		ThinkingLevel  *string   `json:"thinking_level"`
		MaxConcurrency *int      `json:"max_concurrency"`
		Visibility     *string   `json:"visibility"`
		SharedUserIDs  *[]string `json:"shared_user_ids"`
		CopySkills     *bool     `json:"copy_skills"`
		Workspace      string    `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.SourceAgentID) == "" || strings.TrimSpace(args.Name) == "" {
		return toolErrorResult(usageError("source_agent_id and name are required"))
	}
	overrides := map[string]any{"name": args.Name}
	if args.SharedUserIDs != nil {
		overrides["shared_user_ids"] = *args.SharedUserIDs
	}
	if args.Visibility != nil {
		if err := validateAgentVisibilityFlag(*args.Visibility); err != nil {
			return toolErrorResult(usageError("visibility must be workspace, members, or private"))
		}
		overrides["visibility"] = *args.Visibility
	}
	for field, value := range map[string]*string{
		"description": args.Description, "instructions": args.Instructions, "model": args.Model, "thinking_level": args.ThinkingLevel,
	} {
		if value != nil {
			overrides[field] = *value
		}
	}
	if args.RuntimeID != nil {
		rt, err := parseRuntimeIDFlag(*args.RuntimeID)
		if err != nil {
			return toolErrorResult(usageError("runtime_id must be a runtime UUID or none"))
		}
		overrides["runtime_id"] = rt
	}
	if args.MaxConcurrency != nil {
		if *args.MaxConcurrency < 1 {
			return toolErrorResult(usageError("max_concurrency must be at least 1"))
		}
		overrides["max_concurrency"] = *args.MaxConcurrency
	}
	includeSkills := true
	if args.CopySkills != nil {
		includeSkills = *args.CopySkills
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	out, err := copyAgent(ctx, client, strings.TrimSpace(args.SourceAgentID), overrides, includeSkills)
	if err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(out)
}

func (s *mcpStdioServer) callProjectSubResourceGet(ctx context.Context, raw json.RawMessage, suffix string) mcpCallToolResult {
	var args struct {
		ProjectID string `json:"project_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.ProjectID) == "" {
		return toolErrorResult(usageError("project_id is required"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, projectPath(strings.TrimSpace(args.ProjectID))+suffix, nil)
}

func (s *mcpStdioServer) callProjectResourceAdd(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	projectID, _ := args["project_id"].(string)
	ws, _ := args["workspace"].(string)
	if strings.TrimSpace(projectID) == "" {
		return toolErrorResult(usageError("project_id is required"))
	}
	delete(args, "project_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPost, projectPath(strings.TrimSpace(projectID))+"/resources", args)
}

func (s *mcpStdioServer) callProjectResourceUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	projectID, _ := args["project_id"].(string)
	resourceID, _ := args["resource_id"].(string)
	ws, _ := args["workspace"].(string)
	if strings.TrimSpace(projectID) == "" || strings.TrimSpace(resourceID) == "" {
		return toolErrorResult(usageError("project_id and resource_id are required"))
	}
	delete(args, "project_id")
	delete(args, "resource_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, projectPath(strings.TrimSpace(projectID))+"/resources/"+url.PathEscape(strings.TrimSpace(resourceID)), args)
}

func (s *mcpStdioServer) callProjectResourceRemove(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		ProjectID  string `json:"project_id"`
		ResourceID string `json:"resource_id"`
		Workspace  string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.ProjectID) == "" || strings.TrimSpace(args.ResourceID) == "" {
		return toolErrorResult(usageError("project_id and resource_id are required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	if err := client.Do(ctx, http.MethodDelete, projectPath(strings.TrimSpace(args.ProjectID))+"/resources/"+url.PathEscape(strings.TrimSpace(args.ResourceID)), nil, nil); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(map[string]any{"removed": true, "project_id": args.ProjectID, "resource_id": args.ResourceID})
}

func (s *mcpStdioServer) callProjectWorkflowPreview(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		ProjectID  string  `json:"project_id"`
		WorkflowID *string `json:"workflow_id"`
		Workspace  string  `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.ProjectID) == "" {
		return toolErrorResult(usageError("project_id is required"))
	}
	path := projectPath(strings.TrimSpace(args.ProjectID)) + "/workflow-preview"
	if args.WorkflowID != nil && strings.TrimSpace(*args.WorkflowID) != "" {
		wfID, err := parseProjectWorkflowRef(*args.WorkflowID)
		if err != nil {
			return toolErrorResult(err)
		}
		if wfID != nil {
			path += "?workflow_id=" + url.QueryEscape(*wfID)
		}
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
}

func (s *mcpStdioServer) callProjectWorkflowSet(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		ProjectID  string            `json:"project_id"`
		WorkflowID *string           `json:"workflow_id"`
		Remap      map[string]string `json:"remap"`
		Workspace  string            `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.ProjectID) == "" {
		return toolErrorResult(usageError("project_id is required"))
	}
	var wfID *string
	if args.WorkflowID != nil && strings.TrimSpace(*args.WorkflowID) != "" {
		parsed, err := parseProjectWorkflowRef(*args.WorkflowID)
		if err != nil {
			return toolErrorResult(err)
		}
		wfID = parsed
	}
	payload := map[string]any{"workflow_id": wfID}
	if len(args.Remap) > 0 {
		payload["remap"] = args.Remap
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPut, projectPath(strings.TrimSpace(args.ProjectID))+"/workflow", payload)
}

func (s *mcpStdioServer) callWakeupUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		WakeupID     string  `json:"wakeup_id"`
		Prompt       *string `json:"prompt"`
		DelayMinutes *int    `json:"delay_minutes"`
		FireAt       *string `json:"fire_at"`
		WakeNow      *bool   `json:"wake_now"`
		Workspace    string  `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, err := uuid.Parse(strings.TrimSpace(args.WakeupID))
	if err != nil || id == uuid.Nil {
		return toolErrorResult(usageError("wakeup_id must be a valid UUID"))
	}
	payload := map[string]any{}
	if args.Prompt != nil {
		if strings.TrimSpace(*args.Prompt) == "" {
			return toolErrorResult(usageError("prompt must be non-empty"))
		}
		payload["prompt"] = *args.Prompt
	}
	if args.DelayMinutes != nil {
		if *args.DelayMinutes <= 0 {
			return toolErrorResult(usageError("delay_minutes must be a positive integer"))
		}
		payload["delay_minutes"] = *args.DelayMinutes
	}
	if args.FireAt != nil {
		parsedTime, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(*args.FireAt))
		if parseErr != nil {
			return toolErrorResult(usageError("fire_at must be a valid RFC3339 timestamp"))
		}
		payload["fire_at"] = parsedTime.UTC().Format(time.RFC3339Nano)
	}
	if args.WakeNow != nil {
		payload["wake_now"] = *args.WakeNow
	}
	if len(payload) == 0 {
		return toolErrorResult(usageError("provide at least one of prompt, delay_minutes, fire_at, or wake_now"))
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPatch, "/api/wakeups/"+url.PathEscape(id.String()), payload)
}

func (s *mcpStdioServer) callProjectFolderCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ws, _ := args["workspace"].(string)
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPost, projectFoldersPath, args)
}

func (s *mcpStdioServer) callProjectFolderUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, _ := args["folder_id"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError("folder_id is required"))
	}
	ws, _ := args["workspace"].(string)
	delete(args, "folder_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, projectFolderPath(id), args)
}

func (s *mcpStdioServer) callProjectFolderDelete(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		FolderID  string `json:"folder_id"`
		Workspace string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.FolderID) == "" {
		return toolErrorResult(usageError("folder_id is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	if err := client.Do(ctx, http.MethodDelete, projectFolderPath(args.FolderID), nil, nil); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(map[string]any{"deleted": true, "folder_id": args.FolderID})
}

func (s *mcpStdioServer) callQuickActionCreate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	ws, _ := args["workspace"].(string)
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPost, quickActionsPath, args)
}

func (s *mcpStdioServer) callQuickActionUpdate(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args map[string]any
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	id, _ := args["quick_action_id"].(string)
	if strings.TrimSpace(id) == "" {
		return toolErrorResult(usageError("quick_action_id is required"))
	}
	ws, _ := args["workspace"].(string)
	delete(args, "quick_action_id")
	delete(args, "workspace")
	return s.callWorkspaceJSON(ctx, ws, http.MethodPatch, quickActionPath(id), args)
}

func (s *mcpStdioServer) callQuickActionDelete(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		QuickActionID string `json:"quick_action_id"`
		Workspace     string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.QuickActionID) == "" {
		return toolErrorResult(usageError("quick_action_id is required"))
	}
	client, _, err := s.resolveWorkspaceClient(ctx, args.Workspace)
	if err != nil {
		return toolErrorResult(err)
	}
	if err := client.Do(ctx, http.MethodDelete, quickActionPath(args.QuickActionID), nil, nil); err != nil {
		return toolErrorResult(err)
	}
	return toolSuccessResult(map[string]any{"deleted": true, "quick_action_id": args.QuickActionID})
}

func (s *mcpStdioServer) callQuickActionRun(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		QuickActionID string `json:"quick_action_id"`
		Issue         string `json:"issue"`
		Workspace     string `json:"workspace"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	if strings.TrimSpace(args.QuickActionID) == "" || strings.TrimSpace(args.Issue) == "" {
		return toolErrorResult(usageError("quick_action_id and issue are required"))
	}
	path := "/api/issues/" + url.PathEscape(strings.TrimSpace(args.Issue)) + "/quick-actions/" + url.PathEscape(strings.TrimSpace(args.QuickActionID)) + "/run"
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, path, nil)
}
