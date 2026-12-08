package db

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	dbgen "baton/server/pkg/db/generated"
)

// WorkspacePurgeStep defines one batched deletion for a soft-deleted workspace.
// Table and OrderBy are static allowlisted identifiers, never user input.
type WorkspacePurgeStep struct {
	Table   string
	OrderBy string
	Limit   int
}

// WorkspacePurgeSteps lists every workspace-scoped table cleaned up after
// PurgeWorkspaceAttachments, preserving table lock order and deterministic
// row-lock ordering within each batch.
var WorkspacePurgeSteps = []WorkspacePurgeStep{
	// Ranked primary tables.
	{"issue_statuses", "key", 500},
	{"workflows", "id", 500},
	{"project_folders", "id", 500},
	{"projects", "id", 500},
	{"issue_properties", "id", 500},
	{"issues", "id", 500},
	{"chats", "id", 500},
	{"labels", "id", 500},
	{"comments", "(root_id IS NOT NULL), id", 500},
	{"runtimes", "id", 500},
	{"squads", "id", 500},
	{"agents", "id", 500},
	{"skills", "id", 500},
	{"mcp_personal_connections", "id", 500},
	{"mcp_servers", "id", 500},
	{"plugins", "id", 500},
	{"runs", "id", 500},
	{"run_inputs", "id", 500},
	{"peer_asks", "id", 500},
	{"plugin_data", "id", 500},
	{"members", "id", 500},

	// Issue details.
	{"issue_activities", "id", 500},
	{"issue_reviews", "id", 500},
	{"issue_labels", "issue_id, label_id", 500},
	{"issue_dependencies", "issue_id, blocker_id", 500},
	{"issue_subscribers", "issue_id, user_id", 500},
	{"issue_reads", "issue_id, user_id", 500},
	{"issue_summons", "id", 500},
	{"issue_environments", "id", 500},
	{"issue_types", "id", 500},
	{"issue_pull_requests", "id", 500},
	{"issue_reactions", "id", 500},
	{"issue_collab_states", "issue_id", 500},

	// Workspace settings & metadata.
	{"workspace_invites", "id", 500},
	{"daemon_setup_tokens", "id", 500},
	{"workspace_webhooks", "id", 500},
	{"workspace_usage_budgets", "workspace_id", 500},
	{"workspace_issue_counters", "workspace_id", 500},
	{"data_encryption_keys", "id", 500},
	{"issue_views", "id", 500},
	{"quick_actions", "id", 500},
	{"inbox_items", "id", 500},
	{"pins", "id", 500},

	// Project & workflow details.
	{"workflow_steps", "id", 500},
	{"project_members", "project_id, user_id", 500},
	{"project_resources", "id", 500},
	{"project_subscribers", "project_id, user_id", 500},
	{"project_activities", "id", 500},

	// Documents & deliverables.
	{"docs", "id", 500},
	{"doc_folders", "id", 500},
	{"doc_revisions", "id", 500},
	{"doc_comments", "id", 500},
	{"doc_collab_states", "doc_id", 500},
	{"doc_attachment_grants", "doc_id, attachment_id", 500},
	{"issue_deliverable_versions", "id", 500},
	{"issue_deliverables", "id", 500},

	// Discussion details.
	{"comment_reactions", "id", 500},
	{"chat_messages", "id", 500},
	{"chat_user_states", "chat_id, user_id", 500},

	// Agent, skill, squad, MCP & plugin details.
	{"agent_shared_members", "agent_id, user_id", 500},
	{"agent_skills", "agent_id, skill_id", 500},
	{"skill_files", "id", 500},
	{"squad_members", "squad_id, member_type, member_id", 500},
	{"squad_handoffs", "id", 500},
	{"agent_mcp_servers", "agent_id, mcp_server_id", 500},
	{"agent_private_mcp_servers", "id", 500},
	{"mcp_oauth_states", "state", 500},
	{"plugin_files", "id", 500},
	{"agent_plugins", "agent_id, plugin_id", 500},
	{"agent_secrets", "id", 500},
	{"skill_revisions", "id", 500},
	{"agent_prompt_revisions", "id", 500},

	// Runtime details.
	{"runtime_profiles", "id", 500},
	{"runtime_model_pricing", "id", 500},
	{"runtime_rate_limits", "id", 500},
	{"runtime_shared_members", "runtime_id, user_id", 500},

	// Run details.
	{"run_events", "id", 500},
	{"run_usage", "run_id, provider, model", 500},
	{"run_tokens", "id", 500},
	{"run_diffs", "run_id, cumulative", 500},
	{"review_line_comments", "id", 500},
	{"agent_issue_sessions", "agent_id, issue_id, runtime_id", 500},
	{"agent_chat_sessions", "chat_id, agent_id, runtime_id", 500},

	// Schedules & messaging.
	{"wakeups", "id", 500},
	{"autopilots", "id", 500},
	{"autopilot_runs", "id", 500},
	{"im_binding_codes", "channel_id, sender_id", 500},
	{"im_sender_bindings", "id", 500},
	{"message_issue_drafts", "id", 500},
	{"im_inbound_dedup", "channel_id, event_key", 500},
	{"im_thread_sessions", "id", 500},
	{"agent_messaging_channels", "id", 500},
	{"chat_pinned_agents", "user_id, agent_id", 500},
}

// PurgeWorkspaceBatch locks and deletes up to step.Limit rows for wsID from step.Table.
func PurgeWorkspaceBatch(ctx context.Context, exec dbgen.DBTX, wsID uuid.UUID, step WorkspacePurgeStep) (int64, error) {
	tbl := pgx.Identifier{step.Table}.Sanitize()
	stmt := fmt.Sprintf(
		"WITH locked AS MATERIALIZED (SELECT ctid FROM %s WHERE workspace_id = $1 ORDER BY %s LIMIT %d FOR UPDATE) "+
			"DELETE FROM %s WHERE workspace_id = $1 AND ctid IN (SELECT ctid FROM locked)",
		tbl, step.OrderBy, step.Limit, tbl,
	)
	tag, err := exec.Exec(ctx, stmt, wsID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
