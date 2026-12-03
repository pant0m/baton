package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

func chiefOpsMCPTools() []mcpToolDefinition {
	wsProp := map[string]any{"type": "string", "description": "Optional workspace slug or UUID override."}
	return []mcpToolDefinition{
		{
			Name:        "baton_chat_history",
			Description: "Read paginated message history for the current chat run (defaults to BATON_CHAT_ID). Use to inspect earlier turns past the prompt window or verify prior reports.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"chat_id":         map[string]any{"type": "string", "description": "Optional chat UUID (defaults to BATON_CHAT_ID in run context)."},
					"limit":           map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"before_turn_seq": map[string]any{"type": "integer", "minimum": 1},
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
			Description: "Surgically replace an exact unique substring in an issue description with optional revision check.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue", "old_text", "new_text"},
				"properties": map[string]any{
					"issue":     map[string]any{"type": "string", "description": "Issue identifier or UUID."},
					"old_text":  map[string]any{"type": "string", "description": "Exact existing substring (must match uniquely)."},
					"new_text":  map[string]any{"type": "string", "description": "Replacement text."},
					"revision":  map[string]any{"type": "integer", "minimum": 1},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_delete_issue",
			Description: "Delete an issue. Agent run tokens may only delete issues they themselves created.",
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
			Description: "Resolve or unresolve a comment thread on an issue.",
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
			Description: "List agent runs for an issue.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"issue"},
				"properties": map[string]any{
					"issue":     map[string]any{"type": "string"},
					"status":    map[string]any{"type": "string"},
					"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"workspace": wsProp,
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
					"run_id":    map[string]any{"type": "string"},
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
					"run_id":    map[string]any{"type": "string"},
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
					"agent_id":  map[string]any{"type": "string"},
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
					"agent_id":              map[string]any{"type": "string"},
					"name":                  map[string]any{"type": "string"},
					"description":           map[string]any{"type": "string"},
					"instructions":          map[string]any{"type": "string"},
					"runtime_id":            map[string]any{"type": "string"},
					"model":                 map[string]any{"type": "string"},
					"thinking_level":        map[string]any{"type": "string"},
					"max_concurrency":       map[string]any{"type": "integer", "minimum": 1},
					"visibility":            map[string]any{"type": "string", "enum": []string{"workspace", "private"}},
					"conversation_starters": map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"label", "prompt"}, "properties": map[string]any{"label": map[string]any{"type": "string"}, "prompt": map[string]any{"type": "string"}}, "additionalProperties": false}},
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
					"agent_id":  map[string]any{"type": "string"},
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
					"agent_id":  map[string]any{"type": "string"},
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
					"agent_id":  map[string]any{"type": "string"},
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
					"agent_id":  map[string]any{"type": "string"},
					"skill_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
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
					"squad_id":    map[string]any{"type": "string"},
					"member_type": map[string]any{"type": "string", "enum": []string{"agent", "member"}},
					"member_id":   map[string]any{"type": "string"},
					"role":        map[string]any{"type": "string"},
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
				"properties":           map[string]any{"project_id": map[string]any{"type": "string"}, "workspace": wsProp},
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
					"name":        map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
					"status":      map[string]any{"type": "string"},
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
					"project_id":  map[string]any{"type": "string"},
					"name":        map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
					"status":      map[string]any{"type": "string"},
					"workspace":   wsProp,
				},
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
					"name":        map[string]any{"type": "string"},
					"color":       map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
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
					"label_id":    map[string]any{"type": "string"},
					"name":        map[string]any{"type": "string"},
					"color":       map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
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
				"properties":           map[string]any{"workflow_id": map[string]any{"type": "string"}, "workspace": wsProp},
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
					"name":       map[string]any{"type": "string"},
					"layout":     map[string]any{"type": "string", "enum": []string{"list", "board"}},
					"project_id": map[string]any{"type": "string"},
					"filters":    map[string]any{"type": "object"},
					"shared":     map[string]any{"type": "boolean"},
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
					"view_id":   map[string]any{"type": "string"},
					"name":      map[string]any{"type": "string"},
					"layout":    map[string]any{"type": "string", "enum": []string{"list", "board"}},
					"filters":   map[string]any{"type": "object"},
					"shared":    map[string]any{"type": "boolean"},
					"workspace": wsProp,
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_list",
			Description: "List inbox items strictly scoped to the originating member.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab":       map[string]any{"type": "string", "enum": []string{"inbox", "snoozed", "archived", "all"}},
					"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					"workspace": wsProp,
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
			Description: "Mark one of the originating member's inbox items as read.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_unread",
			Description: "Mark one of the originating member's inbox items as unread.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_archive",
			Description: "Archive one of the originating member's inbox items.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_unarchive",
			Description: "Unarchive one of the originating member's inbox items.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_snooze",
			Description: "Snooze one of the originating member's inbox items until an RFC3339 timestamp.",
			InputSchema: map[string]any{
				"type":                 "object",
				"required":             []string{"item_id", "until"},
				"properties":           map[string]any{"item_id": map[string]any{"type": "string"}, "until": map[string]any{"type": "string"}, "workspace": wsProp},
				"additionalProperties": false,
			},
		},
		{
			Name:        "baton_inbox_unsnooze",
			Description: "Unsnooze one of the originating member's inbox items.",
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
					"name":                       map[string]any{"type": "string"},
					"description":                map[string]any{"type": "string"},
					"trigger_kind":               map[string]any{"type": "string", "enum": []string{"schedule", "webhook", "event"}},
					"enabled":                    map[string]any{"type": "boolean"},
					"cron_expression":            map[string]any{"type": "string"},
					"timezone":                   map[string]any{"type": "string"},
					"project_id":                 map[string]any{"type": "string"},
					"assignee_type":              map[string]any{"type": "string", "enum": []string{"agent", "squad", "member"}},
					"assignee_id":                map[string]any{"type": "string"},
					"issue_title_template":       map[string]any{"type": "string"},
					"issue_description_template": map[string]any{"type": "string"},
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
					"autopilot_id":               map[string]any{"type": "string"},
					"name":                       map[string]any{"type": "string"},
					"description":                map[string]any{"type": "string"},
					"enabled":                    map[string]any{"type": "boolean"},
					"cron_expression":            map[string]any{"type": "string"},
					"timezone":                   map[string]any{"type": "string"},
					"project_id":                 map[string]any{"type": []string{"string", "null"}},
					"assignee_type":              map[string]any{"type": "string"},
					"assignee_id":                map[string]any{"type": []string{"string", "null"}},
					"issue_title_template":       map[string]any{"type": "string"},
					"issue_description_template": map[string]any{"type": "string"},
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
	case "baton_chat_history", "baton_wakeup_checkin", "baton_list_issue_runs",
		"baton_get_agent", "baton_project_list", "baton_project_get",
		"baton_label_list", "baton_workflow_list", "baton_workflow_get":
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
	case "baton_cancel_run":
		return s.callRunAction(ctx, raw, "cancel"), true
	case "baton_rerun_run":
		return s.callRunAction(ctx, raw, "retry"), true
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
		Issue     string `json:"issue"`
		Status    string `json:"status"`
		Limit     int    `json:"limit"`
		Workspace string `json:"workspace"`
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
	path := issuePath(strings.TrimSpace(args.Issue)) + "/runs"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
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
		Tab       string `json:"tab"`
		Limit     int    `json:"limit"`
		Workspace string `json:"workspace"`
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
	}
	path := "/api/inbox"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodGet, path, nil)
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
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPost, "/api/inbox/"+url.PathEscape(strings.TrimSpace(args.ItemID))+"/snooze", map[string]any{"until": strings.TrimSpace(args.Until)})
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
