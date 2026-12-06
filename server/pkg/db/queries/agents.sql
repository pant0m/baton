-- name: ListAgents :many
SELECT sqlc.embed(a), rt.last_heartbeat_at
FROM agents a LEFT JOIN runtimes rt ON rt.workspace_id = a.workspace_id AND rt.id = a.runtime_id
WHERE a.workspace_id = @workspace_id AND (a.archived_at IS NULL OR @include_archived::boolean)
    AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, @viewer_id::uuid)
ORDER BY lower(a.name), a.id;

-- name: ListGuestProjectAgents :many
WITH granted AS MATERIALIZED (
    SELECT pm.project_id FROM project_members pm WHERE pm.workspace_id = @workspace_id AND pm.user_id = @user_id
), visible_issues AS MATERIALIZED (
    SELECT i.id, i.assignee_type, i.assignee_id, i.creator_type, i.creator_id FROM issues i
    WHERE i.workspace_id = @workspace_id AND i.project_id IN (SELECT project_id FROM granted)
), visible_docs AS MATERIALIZED (
    SELECT d.id, d.created_by_type, d.created_by_id, d.updated_by_type, d.updated_by_id FROM docs d
    WHERE d.workspace_id = @workspace_id AND d.project_id IN (SELECT project_id FROM granted)
), referenced AS (
    SELECT assignee_id AS agent_id FROM visible_issues WHERE assignee_type = 'agent'
    UNION ALL SELECT creator_id FROM visible_issues WHERE creator_type = 'agent'
    UNION ALL SELECT r.agent_id FROM runs r WHERE r.workspace_id = @workspace_id AND r.issue_id IN (SELECT id FROM visible_issues)
    UNION ALL SELECT c.author_id FROM comments c WHERE c.workspace_id = @workspace_id AND c.author_type = 'agent' AND c.deleted_at IS NULL
        AND c.issue_id IN (SELECT id FROM visible_issues)
    UNION ALL SELECT p.lead_id FROM projects p WHERE p.workspace_id = @workspace_id AND p.lead_type = 'agent' AND p.id IN (SELECT project_id FROM granted)
    UNION ALL SELECT created_by_id FROM visible_docs WHERE created_by_type = 'agent'
    UNION ALL SELECT updated_by_id FROM visible_docs WHERE updated_by_type = 'agent'
    UNION ALL SELECT dc.author_id FROM doc_comments dc WHERE dc.workspace_id = @workspace_id AND dc.author_type = 'agent' AND dc.doc_id IN (SELECT id FROM visible_docs)
    UNION ALL SELECT c.agent_id FROM chats c WHERE c.workspace_id = @workspace_id AND c.doc_thread_id IS NOT NULL AND c.doc_id IN (SELECT id FROM visible_docs)
)
SELECT a.id, a.workspace_id, a.name, a.avatar, a.archived_at, a.created_at, a.updated_at FROM agents a
WHERE a.workspace_id = @workspace_id AND a.visibility = 'workspace' AND (a.archived_at IS NULL OR @include_archived::boolean)
    AND a.id IN (SELECT agent_id FROM referenced)
ORDER BY lower(a.name), a.id;

-- name: GetAgent :one
SELECT * FROM agents WHERE workspace_id = $1 AND id = $2;

-- name: ListAgentsByIDs :many
SELECT * FROM agents WHERE workspace_id = $1 AND id = ANY(sqlc.arg(ids)::uuid[]);

-- name: LockActiveWorkspaceAgents :many
SELECT id FROM agents
WHERE workspace_id = $1 AND id = ANY(sqlc.arg(ids)::uuid[]) AND archived_at IS NULL
    AND visibility = 'workspace'
ORDER BY id
FOR SHARE;

-- name: LockIssuePropertyAgents :many
SELECT id, visibility, created_by FROM agents
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]) AND archived_at IS NULL
ORDER BY id
FOR SHARE;

-- name: LockAgentForWrite :one
SELECT * FROM agents WHERE workspace_id = $1 AND id = $2
FOR UPDATE;

-- name: CreateAgent :one
INSERT INTO agents (
    workspace_id, runtime_id, name, description, avatar, instructions, model, thinking_level,
    env_vars, custom_args, max_concurrency, max_run_tokens, max_run_cost_usd,
    doom_loop_protection, created_by, created_at, updated_at, visibility, conversation_starters,
    tool_details_visibility
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $16, $17, $18, $19)
RETURNING *;

-- name: UpdateAgent :one
UPDATE agents SET runtime_id = $3, name = $4, description = $5, avatar = $6, instructions = $7,
    model = $8, thinking_level = $9, env_vars = $10, custom_args = $11,
    max_concurrency = $12, max_run_tokens = $13, max_run_cost_usd = $14,
    doom_loop_protection = $15, updated_at = $16, visibility = $17, conversation_starters = $18,
    tool_details_visibility = $19
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: AgentHasSharedBindings :one
SELECT EXISTS (
    SELECT 1 FROM chats c
    WHERE c.workspace_id = @workspace_id::uuid AND c.agent_id = @agent_id::uuid AND c.visibility = 'workspace'
    UNION ALL
    SELECT 1 FROM squads s
    WHERE s.workspace_id = @workspace_id::uuid AND leader_agent_id = @agent_id::uuid AND archived_at IS NULL
    UNION ALL
    SELECT 1 FROM squad_members m
    JOIN squads s ON s.workspace_id = m.workspace_id AND s.id = m.squad_id
    WHERE m.workspace_id = @workspace_id::uuid AND m.member_type = 'agent' AND m.member_id = @agent_id::uuid AND s.archived_at IS NULL
    UNION ALL
    SELECT 1 FROM workflow_steps w
    WHERE w.workspace_id = @workspace_id::uuid AND handler_type = 'agent' AND handler_id = @agent_id::uuid
    UNION ALL
    SELECT 1 FROM issue_types t
    WHERE t.workspace_id = @workspace_id::uuid AND default_assignee_type = 'agent' AND default_assignee_id = @agent_id::uuid
    UNION ALL
    SELECT 1 FROM quick_actions a
    WHERE a.workspace_id = @workspace_id::uuid AND a.target_agent_id = @agent_id::uuid
        AND (
            a.visibility = 'workspace'
            OR (@block_other_private_actions::boolean AND a.created_by <> (
                SELECT ag.created_by FROM agents ag WHERE ag.workspace_id = @workspace_id::uuid AND ag.id = @agent_id::uuid
            ))
        )
    UNION ALL
    SELECT 1 FROM autopilots a
    WHERE a.workspace_id = @workspace_id::uuid AND a.assignee_type = 'agent' AND a.assignee_id = @agent_id::uuid
    UNION ALL
    SELECT 1 FROM issues i
    WHERE i.workspace_id = @workspace_id::uuid AND i.assignee_type = 'agent' AND i.assignee_id = @agent_id::uuid
        AND i.dependency_start_held
    UNION ALL
    SELECT 1 FROM runs r
    WHERE r.workspace_id = @workspace_id::uuid AND r.agent_id = @agent_id::uuid AND r.status IN ('queued', 'claimed', 'running')
);

-- name: SetAgentArchivedAt :one
UPDATE agents SET archived_at = $3, updated_at = $4
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: GetWorkspaceChiefOfStaff :one
SELECT * FROM agents
WHERE workspace_id = $1 AND is_chief_of_staff = TRUE AND archived_at IS NULL
LIMIT 1;

-- name: GetWorkspaceChiefOfStaffAny :one
SELECT * FROM agents
WHERE workspace_id = $1 AND is_chief_of_staff = TRUE
LIMIT 1;

-- name: CreateChiefOfStaffAgent :one
INSERT INTO agents (
    workspace_id, runtime_id, name, description, instructions, model, thinking_level,
    env_vars, custom_args, max_concurrency, is_chief_of_staff, created_by, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, '', '', '{}'::jsonb, '[]'::jsonb, 6, TRUE, $6, $7, $7)
RETURNING *;

-- name: BindAgentRuntimeIfUnbound :one
UPDATE agents SET runtime_id = $3, updated_at = $4
WHERE workspace_id = $1 AND id = $2 AND runtime_id IS NULL AND archived_at IS NULL
RETURNING *;

-- name: UpdateAgentFallbackRoutes :one
UPDATE agents SET fallback_routes = $3, updated_at = $4
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: UpdateAgentPrompt :one
UPDATE agents SET description = $3, instructions = $4, conversation_starters = $5, updated_at = $6
WHERE workspace_id = $1 AND id = $2
RETURNING *;

-- name: RestoreChiefOfStaff :one
UPDATE agents SET archived_at = NULL, name = $3, updated_at = $4
WHERE workspace_id = $1 AND id = $2 AND is_chief_of_staff
RETURNING *;

-- name: FirstRuntimeForChiefOfStaff :one
SELECT id FROM runtimes WHERE workspace_id = $1 AND sharing_mode = 'workspace'
ORDER BY lower(COALESCE(NULLIF(custom_machine_name, ''), machine_name)), cli_kind, id LIMIT 1 FOR SHARE;

-- name: AgentVisibleToMember :one
SELECT agent_visible_to(@workspace_id::uuid, @agent_id::uuid, 'members', @creator_id::uuid, @viewer_id::uuid)::boolean;

-- name: ListAgentSharedUserIDs :many
SELECT user_id FROM agent_shared_members WHERE workspace_id = @workspace_id AND agent_id = @agent_id ORDER BY user_id;

-- name: DeleteAgentSharedMembers :exec
DELETE FROM agent_shared_members WHERE workspace_id = @workspace_id AND agent_id = @agent_id;

-- name: InsertAgentSharedMembers :exec
INSERT INTO agent_shared_members (workspace_id, agent_id, user_id)
SELECT @workspace_id, @agent_id, unnest(@user_ids::uuid[]);

-- name: DeleteAgentSharedMembersByUser :exec
DELETE FROM agent_shared_members WHERE workspace_id = ANY(@workspace_ids::uuid[]) AND user_id = @user_id;

-- name: ListAgentViewers :many
SELECT m.user_id FROM members m JOIN agents a ON a.workspace_id = m.workspace_id
WHERE m.workspace_id = @workspace_id AND a.id = @agent_id
    AND agent_visible_to(a.workspace_id, a.id, a.visibility, a.created_by, m.user_id)
ORDER BY m.user_id;
