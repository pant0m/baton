-- name: PurgeWorkspaceIssueStatuses :execrows
WITH locked AS MATERIALIZED (
    SELECT key FROM issue_statuses WHERE issue_statuses.workspace_id = @workspace_id
    ORDER BY key LIMIT 500 FOR UPDATE
)
DELETE FROM issue_statuses
WHERE issue_statuses.workspace_id = @workspace_id AND issue_statuses.key IN (SELECT key FROM locked);

-- name: PurgeWorkspaceWorkflows :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM workflows WHERE workflows.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM workflows
WHERE workflows.workspace_id = @workspace_id AND workflows.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceProjects :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM projects WHERE projects.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM projects
WHERE projects.workspace_id = @workspace_id AND projects.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceIssueProperties :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM issue_properties WHERE issue_properties.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM issue_properties
WHERE issue_properties.workspace_id = @workspace_id AND issue_properties.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceIssues :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM issues WHERE issues.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM issues
WHERE issues.workspace_id = @workspace_id AND issues.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceChats :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM chats WHERE chats.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM chats
WHERE chats.workspace_id = @workspace_id AND chats.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceLabels :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM labels WHERE labels.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM labels
WHERE labels.workspace_id = @workspace_id AND labels.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceComments :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM comments WHERE comments.workspace_id = @workspace_id
    ORDER BY (root_id IS NOT NULL), id LIMIT 500 FOR UPDATE
)
DELETE FROM comments
WHERE comments.workspace_id = @workspace_id AND comments.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceRuntimes :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM runtimes WHERE runtimes.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM runtimes
WHERE runtimes.workspace_id = @workspace_id AND runtimes.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceSquads :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM squads WHERE squads.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM squads
WHERE squads.workspace_id = @workspace_id AND squads.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceAgents :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM agents WHERE agents.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM agents
WHERE agents.workspace_id = @workspace_id AND agents.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceSkills :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM skills WHERE skills.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM skills
WHERE skills.workspace_id = @workspace_id AND skills.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceMCPServers :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM mcp_servers WHERE mcp_servers.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM mcp_servers
WHERE mcp_servers.workspace_id = @workspace_id AND mcp_servers.id IN (SELECT id FROM locked);

-- name: PurgeWorkspacePlugins :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM plugins WHERE plugins.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM plugins
WHERE plugins.workspace_id = @workspace_id AND plugins.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceRuns :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM runs WHERE runs.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM runs
WHERE runs.workspace_id = @workspace_id AND runs.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceRunInputs :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM run_inputs WHERE run_inputs.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM run_inputs
WHERE run_inputs.workspace_id = @workspace_id AND run_inputs.id IN (SELECT id FROM locked);

-- name: PurgeWorkspacePeerAsks :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM peer_asks WHERE peer_asks.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM peer_asks
WHERE peer_asks.workspace_id = @workspace_id AND peer_asks.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceMembers :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM members WHERE members.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
)
DELETE FROM members
WHERE members.workspace_id = @workspace_id AND members.id IN (SELECT id FROM locked);

-- name: PurgeWorkspaceAttachments :execrows
WITH locked AS MATERIALIZED (
    SELECT id FROM attachments WHERE attachments.workspace_id = @workspace_id
    ORDER BY id LIMIT 500 FOR UPDATE
), queued AS (
    INSERT INTO attachment_file_deletions (id, workspace_id, storage_key, created_at)
    SELECT a.id, a.workspace_id, a.storage_key, @now FROM attachments a JOIN locked USING (id)
    WHERE a.workspace_id = @workspace_id
    RETURNING id
)
DELETE FROM attachments WHERE attachments.workspace_id = @workspace_id AND id IN (SELECT id FROM queued);

-- name: PurgeWorkspaceIMDedup :execrows
DELETE FROM im_inbound_dedup
WHERE im_inbound_dedup.workspace_id = @workspace_id AND ctid IN (
    SELECT d.ctid FROM im_inbound_dedup d
    WHERE d.workspace_id = @workspace_id
    ORDER BY d.channel_id, d.event_key LIMIT 500 FOR UPDATE OF d
);

-- name: PurgeWorkspaceIssueDetails :one
WITH removed_issue_activities AS (
    DELETE FROM issue_activities WHERE issue_activities.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_activities WHERE issue_activities.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_reviews AS (
    DELETE FROM issue_reviews WHERE issue_reviews.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_reviews WHERE issue_reviews.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_labels AS (
    DELETE FROM issue_labels WHERE issue_labels.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_labels WHERE issue_labels.workspace_id = @workspace_id
        ORDER BY issue_id, label_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_dependencies AS (
    DELETE FROM issue_dependencies WHERE issue_dependencies.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_dependencies WHERE issue_dependencies.workspace_id = @workspace_id
        ORDER BY issue_id, blocker_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_subscribers AS (
    DELETE FROM issue_subscribers WHERE issue_subscribers.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_subscribers WHERE issue_subscribers.workspace_id = @workspace_id
        ORDER BY issue_id, user_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_reads AS (
    DELETE FROM issue_reads WHERE issue_reads.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_reads WHERE issue_reads.workspace_id = @workspace_id
        ORDER BY issue_id, user_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_summons AS (
    DELETE FROM issue_summons WHERE issue_summons.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_summons WHERE issue_summons.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_environments AS (
    DELETE FROM issue_environments WHERE issue_environments.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_environments WHERE issue_environments.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_types AS (
    DELETE FROM issue_types WHERE issue_types.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_types WHERE issue_types.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_pull_requests AS (
    DELETE FROM issue_pull_requests WHERE issue_pull_requests.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_pull_requests WHERE issue_pull_requests.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_reactions AS (
    DELETE FROM issue_reactions WHERE issue_reactions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_reactions WHERE issue_reactions.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_collab_states AS (
    DELETE FROM issue_collab_states WHERE issue_collab_states.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_collab_states WHERE issue_collab_states.workspace_id = @workspace_id
        ORDER BY issue_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_issue_activities
    UNION ALL
    SELECT deleted FROM removed_issue_reviews
    UNION ALL
    SELECT deleted FROM removed_issue_labels
    UNION ALL
    SELECT deleted FROM removed_issue_dependencies
    UNION ALL
    SELECT deleted FROM removed_issue_subscribers
    UNION ALL
    SELECT deleted FROM removed_issue_reads
    UNION ALL
    SELECT deleted FROM removed_issue_summons
    UNION ALL
    SELECT deleted FROM removed_issue_environments
    UNION ALL
    SELECT deleted FROM removed_issue_types
    UNION ALL
    SELECT deleted FROM removed_issue_pull_requests
    UNION ALL
    SELECT deleted FROM removed_issue_reactions
    UNION ALL
    SELECT deleted FROM removed_issue_collab_states
) removed;

-- name: PurgeWorkspaceSettings :one
WITH removed_workspace_invites AS (
    DELETE FROM workspace_invites WHERE workspace_invites.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM workspace_invites WHERE workspace_invites.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_daemon_setup_tokens AS (
    DELETE FROM daemon_setup_tokens WHERE daemon_setup_tokens.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM daemon_setup_tokens WHERE daemon_setup_tokens.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_workspace_webhooks AS (
    DELETE FROM workspace_webhooks WHERE workspace_webhooks.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM workspace_webhooks WHERE workspace_webhooks.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_workspace_usage_budgets AS (
    DELETE FROM workspace_usage_budgets WHERE workspace_usage_budgets.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM workspace_usage_budgets WHERE workspace_usage_budgets.workspace_id = @workspace_id
        ORDER BY workspace_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_data_encryption_keys AS (
    DELETE FROM data_encryption_keys WHERE data_encryption_keys.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM data_encryption_keys WHERE data_encryption_keys.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_views AS (
    DELETE FROM issue_views WHERE issue_views.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_views WHERE issue_views.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_quick_actions AS (
    DELETE FROM quick_actions WHERE quick_actions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM quick_actions WHERE quick_actions.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_inbox_items AS (
    DELETE FROM inbox_items WHERE inbox_items.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM inbox_items WHERE inbox_items.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_pins AS (
    DELETE FROM pins WHERE pins.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM pins WHERE pins.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_workspace_invites
    UNION ALL
    SELECT deleted FROM removed_daemon_setup_tokens
    UNION ALL
    SELECT deleted FROM removed_workspace_webhooks
    UNION ALL
    SELECT deleted FROM removed_workspace_usage_budgets
    UNION ALL
    SELECT deleted FROM removed_data_encryption_keys
    UNION ALL
    SELECT deleted FROM removed_issue_views
    UNION ALL
    SELECT deleted FROM removed_quick_actions
    UNION ALL
    SELECT deleted FROM removed_inbox_items
    UNION ALL
    SELECT deleted FROM removed_pins
) removed;

-- name: PurgeWorkspaceProjectWorkflowDetails :one
WITH removed_workflow_steps AS (
    DELETE FROM workflow_steps WHERE workflow_steps.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM workflow_steps WHERE workflow_steps.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_project_members AS (
    DELETE FROM project_members WHERE project_members.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM project_members WHERE project_members.workspace_id = @workspace_id
        ORDER BY project_id, user_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_project_resources AS (
    DELETE FROM project_resources WHERE project_resources.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM project_resources WHERE project_resources.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_workflow_steps
    UNION ALL
    SELECT deleted FROM removed_project_members
    UNION ALL
    SELECT deleted FROM removed_project_resources
) removed;

-- name: PurgeWorkspaceProjectActivityDetails :one
WITH removed_project_subscribers AS (
    DELETE FROM project_subscribers WHERE project_subscribers.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM project_subscribers WHERE project_subscribers.workspace_id = @workspace_id
        ORDER BY project_id, user_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_project_activities AS (
    DELETE FROM project_activities WHERE project_activities.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM project_activities WHERE project_activities.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_project_subscribers
    UNION ALL
    SELECT deleted FROM removed_project_activities
) removed;

-- name: PurgeWorkspaceDocumentDetails :one
WITH removed_docs AS (
    DELETE FROM docs WHERE docs.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM docs WHERE docs.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_doc_folders AS (
    DELETE FROM doc_folders WHERE doc_folders.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM doc_folders WHERE doc_folders.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_doc_revisions AS (
    DELETE FROM doc_revisions WHERE doc_revisions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM doc_revisions WHERE doc_revisions.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_doc_comments AS (
    DELETE FROM doc_comments WHERE doc_comments.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM doc_comments WHERE doc_comments.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_doc_collab_states AS (
    DELETE FROM doc_collab_states WHERE doc_collab_states.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM doc_collab_states WHERE doc_collab_states.workspace_id = @workspace_id
        ORDER BY doc_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_doc_attachment_grants AS (
    DELETE FROM doc_attachment_grants WHERE doc_attachment_grants.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM doc_attachment_grants WHERE doc_attachment_grants.workspace_id = @workspace_id
        ORDER BY doc_id, attachment_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_deliverable_versions AS (
    DELETE FROM issue_deliverable_versions WHERE issue_deliverable_versions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_deliverable_versions WHERE issue_deliverable_versions.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_issue_deliverables AS (
    DELETE FROM issue_deliverables WHERE issue_deliverables.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM issue_deliverables WHERE issue_deliverables.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_docs
    UNION ALL
    SELECT deleted FROM removed_doc_folders
    UNION ALL
    SELECT deleted FROM removed_doc_revisions
    UNION ALL
    SELECT deleted FROM removed_doc_comments
    UNION ALL
    SELECT deleted FROM removed_doc_collab_states
    UNION ALL
    SELECT deleted FROM removed_doc_attachment_grants
    UNION ALL
    SELECT deleted FROM removed_issue_deliverable_versions
    UNION ALL
    SELECT deleted FROM removed_issue_deliverables
) removed;

-- name: PurgeWorkspaceDiscussionDetails :one
WITH removed_comment_reactions AS (
    DELETE FROM comment_reactions WHERE comment_reactions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM comment_reactions WHERE comment_reactions.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_chat_messages AS (
    DELETE FROM chat_messages WHERE chat_messages.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM chat_messages WHERE chat_messages.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_chat_user_states AS (
    DELETE FROM chat_user_states WHERE chat_user_states.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM chat_user_states WHERE chat_user_states.workspace_id = @workspace_id
        ORDER BY chat_id, user_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_comment_reactions
    UNION ALL
    SELECT deleted FROM removed_chat_messages
    UNION ALL
    SELECT deleted FROM removed_chat_user_states
) removed;

-- name: PurgeWorkspaceAgentDetails :one
WITH removed_agent_shares AS (
    DELETE FROM agent_shared_members WHERE agent_shared_members.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_shared_members WHERE agent_shared_members.workspace_id = @workspace_id
        ORDER BY agent_id, user_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_agent_skills AS (
    DELETE FROM agent_skills WHERE agent_skills.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_skills WHERE agent_skills.workspace_id = @workspace_id
        ORDER BY agent_id, skill_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_skill_files AS (
    DELETE FROM skill_files WHERE skill_files.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM skill_files WHERE skill_files.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_squad_members AS (
    DELETE FROM squad_members WHERE squad_members.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM squad_members WHERE squad_members.workspace_id = @workspace_id
        ORDER BY squad_id, member_type, member_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_squad_handoffs AS (
    DELETE FROM squad_handoffs WHERE squad_handoffs.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM squad_handoffs WHERE squad_handoffs.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_agent_mcp_servers AS (
    DELETE FROM agent_mcp_servers WHERE agent_mcp_servers.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_mcp_servers WHERE agent_mcp_servers.workspace_id = @workspace_id
        ORDER BY agent_id, mcp_server_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_agent_private_mcp_servers AS (
    DELETE FROM agent_private_mcp_servers WHERE agent_private_mcp_servers.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_private_mcp_servers WHERE agent_private_mcp_servers.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_mcp_oauth_states AS (
    DELETE FROM mcp_oauth_states WHERE mcp_oauth_states.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM mcp_oauth_states WHERE mcp_oauth_states.workspace_id = @workspace_id
        ORDER BY state LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_plugin_files AS (
    DELETE FROM plugin_files WHERE plugin_files.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM plugin_files WHERE plugin_files.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_agent_plugins AS (
    DELETE FROM agent_plugins WHERE agent_plugins.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_plugins WHERE agent_plugins.workspace_id = @workspace_id
        ORDER BY agent_id, plugin_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_agent_secrets AS (
    DELETE FROM agent_secrets WHERE agent_secrets.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_secrets WHERE agent_secrets.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_agent_shares
    UNION ALL
    SELECT deleted FROM removed_agent_skills
    UNION ALL
    SELECT deleted FROM removed_skill_files
    UNION ALL
    SELECT deleted FROM removed_squad_members
    UNION ALL
    SELECT deleted FROM removed_squad_handoffs
    UNION ALL
    SELECT deleted FROM removed_agent_mcp_servers
    UNION ALL
    SELECT deleted FROM removed_agent_private_mcp_servers
    UNION ALL
    SELECT deleted FROM removed_mcp_oauth_states
    UNION ALL
    SELECT deleted FROM removed_plugin_files
    UNION ALL
    SELECT deleted FROM removed_agent_plugins
    UNION ALL
    SELECT deleted FROM removed_agent_secrets
) removed;

-- name: PurgeWorkspaceRevisions :one
WITH removed_skill_revisions AS (
    DELETE FROM skill_revisions WHERE skill_revisions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM skill_revisions WHERE skill_revisions.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_agent_prompt_revisions AS (
    DELETE FROM agent_prompt_revisions WHERE agent_prompt_revisions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_prompt_revisions WHERE agent_prompt_revisions.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_skill_revisions
    UNION ALL
    SELECT deleted FROM removed_agent_prompt_revisions
) removed;

-- name: PurgeWorkspaceRuntimeDetails :one
WITH removed_runtime_profiles AS (
    DELETE FROM runtime_profiles WHERE runtime_profiles.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM runtime_profiles WHERE runtime_profiles.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_runtime_model_pricing AS (
    DELETE FROM runtime_model_pricing WHERE runtime_model_pricing.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM runtime_model_pricing WHERE runtime_model_pricing.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_runtime_rate_limits AS (
    DELETE FROM runtime_rate_limits WHERE runtime_rate_limits.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM runtime_rate_limits WHERE runtime_rate_limits.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_runtime_shared_members AS (
    DELETE FROM runtime_shared_members WHERE runtime_shared_members.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM runtime_shared_members WHERE runtime_shared_members.workspace_id = @workspace_id
        ORDER BY runtime_id, user_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_runtime_profiles
    UNION ALL
    SELECT deleted FROM removed_runtime_model_pricing
    UNION ALL
    SELECT deleted FROM removed_runtime_rate_limits
    UNION ALL
    SELECT deleted FROM removed_runtime_shared_members
) removed;

-- name: PurgeWorkspaceRunDetails :one
WITH removed_run_events AS (
    DELETE FROM run_events WHERE run_events.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM run_events WHERE run_events.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_run_usage AS (
    DELETE FROM run_usage WHERE run_usage.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM run_usage WHERE run_usage.workspace_id = @workspace_id
        ORDER BY run_id, provider, model LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_run_tokens AS (
    DELETE FROM run_tokens WHERE run_tokens.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM run_tokens WHERE run_tokens.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_run_diffs AS (
    DELETE FROM run_diffs WHERE run_diffs.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM run_diffs WHERE run_diffs.workspace_id = @workspace_id
        ORDER BY run_id, cumulative LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_review_line_comments AS (
    DELETE FROM review_line_comments WHERE review_line_comments.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM review_line_comments WHERE review_line_comments.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_agent_issue_sessions AS (
    DELETE FROM agent_issue_sessions WHERE agent_issue_sessions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_issue_sessions WHERE agent_issue_sessions.workspace_id = @workspace_id
        ORDER BY agent_id, issue_id, runtime_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_agent_chat_sessions AS (
    DELETE FROM agent_chat_sessions WHERE agent_chat_sessions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_chat_sessions WHERE agent_chat_sessions.workspace_id = @workspace_id
        ORDER BY chat_id, agent_id, runtime_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_run_events
    UNION ALL
    SELECT deleted FROM removed_run_usage
    UNION ALL
    SELECT deleted FROM removed_run_tokens
    UNION ALL
    SELECT deleted FROM removed_run_diffs
    UNION ALL
    SELECT deleted FROM removed_review_line_comments
    UNION ALL
    SELECT deleted FROM removed_agent_issue_sessions
    UNION ALL
    SELECT deleted FROM removed_agent_chat_sessions
) removed;

-- name: PurgeWorkspaceSchedules :one
WITH removed_wakeups AS (
    DELETE FROM wakeups WHERE wakeups.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM wakeups WHERE wakeups.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_autopilots AS (
    DELETE FROM autopilots WHERE autopilots.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM autopilots WHERE autopilots.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_autopilot_runs AS (
    DELETE FROM autopilot_runs WHERE autopilot_runs.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM autopilot_runs WHERE autopilot_runs.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_wakeups
    UNION ALL
    SELECT deleted FROM removed_autopilots
    UNION ALL
    SELECT deleted FROM removed_autopilot_runs
) removed;

-- name: PurgeWorkspaceIMBindingCodes :execrows
DELETE FROM im_binding_codes WHERE im_binding_codes.workspace_id = @workspace_id AND ctid IN (
    SELECT c.ctid FROM im_binding_codes c WHERE c.workspace_id = @workspace_id
    ORDER BY c.channel_id, c.sender_id LIMIT 100 FOR UPDATE
);

-- name: PurgeWorkspaceIMBindings :execrows
DELETE FROM im_sender_bindings WHERE im_sender_bindings.workspace_id = @workspace_id AND id IN (
    SELECT b.id FROM im_sender_bindings b WHERE b.workspace_id = @workspace_id ORDER BY b.id LIMIT 100 FOR UPDATE
);

-- name: PurgeWorkspaceMessageDrafts :execrows
DELETE FROM message_issue_drafts WHERE message_issue_drafts.workspace_id = @workspace_id AND id IN (
    SELECT d.id FROM message_issue_drafts d WHERE d.workspace_id = @workspace_id ORDER BY d.id LIMIT 100 FOR UPDATE
);

-- name: PurgeWorkspaceMessaging :one
WITH removed_im_thread_sessions AS (
    DELETE FROM im_thread_sessions WHERE im_thread_sessions.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM im_thread_sessions WHERE im_thread_sessions.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
), removed_agent_messaging_channels AS (
    DELETE FROM agent_messaging_channels WHERE agent_messaging_channels.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM agent_messaging_channels WHERE agent_messaging_channels.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM (
    SELECT deleted FROM removed_im_thread_sessions
    UNION ALL
    SELECT deleted FROM removed_agent_messaging_channels
) removed;

-- name: PurgeWorkspaceProjectFolders :one
WITH removed AS (
    DELETE FROM project_folders WHERE project_folders.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM project_folders WHERE project_folders.workspace_id = @workspace_id
        ORDER BY id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM removed;

-- name: PurgeWorkspaceChatPinnedAgents :one
WITH removed_chat_pinned_agents AS (
    DELETE FROM chat_pinned_agents WHERE chat_pinned_agents.workspace_id = @workspace_id AND ctid IN (
        SELECT ctid FROM chat_pinned_agents WHERE chat_pinned_agents.workspace_id = @workspace_id
        ORDER BY user_id, agent_id LIMIT 100 FOR UPDATE
    )
    RETURNING 1 AS deleted
)
SELECT count(*) FROM removed_chat_pinned_agents;
