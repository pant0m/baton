-- name: ListAutopilots :many
SELECT * FROM autopilots
WHERE workspace_id = $1
ORDER BY created_at DESC, id DESC;

-- name: GetAutopilot :one
SELECT * FROM autopilots
WHERE workspace_id = $1 AND id = $2;

-- name: LockAutopilot :one
SELECT * FROM autopilots
WHERE workspace_id = @workspace_id AND id = @id
FOR UPDATE;

-- name: GetAutopilotByWebhookToken :one
SELECT * FROM autopilots
WHERE webhook_token = $1 AND webhook_token <> '' AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = autopilots.workspace_id AND deleted_at IS NULL);

-- name: ListEnabledEventAutopilots :many
SELECT * FROM autopilots
WHERE workspace_id = $1 AND enabled AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = autopilots.workspace_id AND deleted_at IS NULL) AND trigger_kind IN ('issue_status', 'comment_phrase', 'multi')
ORDER BY created_at ASC, id ASC;

-- name: CreateAutopilot :one
INSERT INTO autopilots (
    workspace_id, name, description, execution_mode, trigger_kind, enabled, cron_expression, timezone,
    webhook_token, payload_filter_path, payload_filter_value, conditions, project_id,
    assignee_type, assignee_id, issue_title_template, issue_description_template,
    next_run_at, created_by, created_at, updated_at
) VALUES (
    @workspace_id, @name, @description, @execution_mode, @trigger_kind, @enabled, @cron_expression, @timezone,
    @webhook_token, @payload_filter_path, @payload_filter_value, @conditions, @project_id,
    @assignee_type, @assignee_id, @issue_title_template, @issue_description_template,
    @next_run_at, @created_by, @created_at, @created_at
)
RETURNING *;

-- name: UpdateAutopilot :one
UPDATE autopilots
SET name = @name, description = @description, execution_mode = @execution_mode, run_chat_id = @run_chat_id,
    trigger_kind = @trigger_kind, enabled = @enabled,
    cron_expression = @cron_expression, timezone = @timezone, webhook_token = @webhook_token,
    payload_filter_path = @payload_filter_path, payload_filter_value = @payload_filter_value,
    conditions = @conditions, project_id = @project_id, assignee_type = @assignee_type, assignee_id = @assignee_id,
    issue_title_template = @issue_title_template, issue_description_template = @issue_description_template,
    next_run_at = @next_run_at, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteAutopilot :execrows
DELETE FROM autopilots WHERE workspace_id = $1 AND id = $2;

-- name: DeleteAutopilotRuns :exec
DELETE FROM autopilot_runs WHERE workspace_id = $1 AND autopilot_id = $2;

-- name: ListDueAutopilots :many
SELECT * FROM autopilots
WHERE enabled AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = autopilots.workspace_id AND deleted_at IS NULL)
    AND (trigger_kind = 'schedule' OR trigger_kind = 'multi')
    AND next_run_at IS NOT NULL
    AND next_run_at <= $1
ORDER BY next_run_at ASC, id ASC
LIMIT 50;

-- name: ClaimDueAutopilot :one
UPDATE autopilots
SET next_run_at = @next_run_at, updated_at = @updated_at
WHERE autopilots.id = @id
    AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = autopilots.workspace_id AND deleted_at IS NULL)
    AND enabled
    AND (trigger_kind = 'schedule' OR trigger_kind = 'multi')
    AND next_run_at = @expected_next_run_at
RETURNING *;

-- name: RecordAutopilotExecution :exec
UPDATE autopilots
SET last_run_at = @last_run_at, run_count = run_count + 1, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id;

-- name: RecordAutopilotRunChatExecution :exec
UPDATE autopilots
SET run_chat_id = @run_chat_id, last_run_at = @last_run_at, run_count = run_count + 1, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id;

-- name: CreateAutopilotRun :one
INSERT INTO autopilot_runs (
    workspace_id, autopilot_id, source, trigger_source, status,
    issue_id, issue_identifier, chat_id, run_id, source_issue_id, source_comment_id,
    error_message, created_at
)
SELECT w.id, @autopilot_id, @source, @trigger_source, @status,
    @issue_id, @issue_identifier, @chat_id, @run_id, @source_issue_id, @source_comment_id,
    @error_message, @created_at
FROM workspaces w WHERE w.id = @workspace_id AND w.deleted_at IS NULL
FOR SHARE OF w
RETURNING *;

-- name: InsertAutopilotRun :one
INSERT INTO autopilot_runs (
    workspace_id, autopilot_id, source, trigger_source, status,
    issue_id, issue_identifier, chat_id, run_id, source_issue_id, source_comment_id,
    error_message, created_at
) VALUES (
    @workspace_id, @autopilot_id, @source, @trigger_source, @status,
    @issue_id, @issue_identifier, @chat_id, @run_id, @source_issue_id, @source_comment_id,
    @error_message, @created_at
)
RETURNING *;

-- name: ListAutopilotRuns :many
SELECT * FROM autopilot_runs
WHERE workspace_id = @workspace_id AND autopilot_id = @autopilot_id
ORDER BY created_at DESC, id DESC
LIMIT @page_size;

-- name: PauseProjectAutopilots :many
UPDATE autopilots SET enabled = FALSE, next_run_at = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND project_id = @project_id::uuid AND enabled
RETURNING id;

-- name: PauseAndClearProjectAutopilots :many
UPDATE autopilots SET enabled = FALSE, next_run_at = NULL, project_id = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND project_id = @project_id::uuid
RETURNING id;

-- name: LockAgentAutopilots :many
SELECT id FROM autopilots
WHERE workspace_id = @workspace_id AND assignee_type = 'agent' AND assignee_id = @agent_id::uuid AND enabled
ORDER BY id FOR UPDATE;

-- name: PauseAutopilotsByIDs :many
UPDATE autopilots SET enabled = FALSE, next_run_at = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[]) AND enabled
RETURNING id;

-- name: HasEnabledAgentAutopilot :one
SELECT EXISTS (
    SELECT 1 FROM autopilots
    WHERE workspace_id = @workspace_id AND assignee_type = 'agent' AND assignee_id = @agent_id::uuid AND enabled
);
