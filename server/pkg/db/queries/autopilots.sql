-- name: ListAutopilots :many
SELECT * FROM autopilots
WHERE workspace_id = $1
ORDER BY created_at DESC, id DESC;

-- name: GetAutopilot :one
SELECT * FROM autopilots
WHERE workspace_id = $1 AND id = $2;

-- name: GetAutopilotByWebhookToken :one
SELECT * FROM autopilots
WHERE webhook_token = $1 AND webhook_token <> '';

-- name: CreateAutopilot :one
INSERT INTO autopilots (
    workspace_id, name, description, trigger_kind, enabled, cron_expression, timezone,
    webhook_token, payload_filter_path, payload_filter_value, project_id,
    assignee_type, assignee_id, issue_title_template, issue_description_template,
    next_run_at, created_by, created_at, updated_at
) VALUES (
    @workspace_id, @name, @description, @trigger_kind, @enabled, @cron_expression, @timezone,
    @webhook_token, @payload_filter_path, @payload_filter_value, @project_id,
    @assignee_type, @assignee_id, @issue_title_template, @issue_description_template,
    @next_run_at, @created_by, @created_at, @created_at
)
RETURNING *;

-- name: UpdateAutopilot :one
UPDATE autopilots
SET name = @name, description = @description, trigger_kind = @trigger_kind, enabled = @enabled,
    cron_expression = @cron_expression, timezone = @timezone, webhook_token = @webhook_token,
    payload_filter_path = @payload_filter_path, payload_filter_value = @payload_filter_value,
    project_id = @project_id, assignee_type = @assignee_type, assignee_id = @assignee_id,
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
WHERE enabled AND trigger_kind = 'schedule' AND next_run_at IS NOT NULL AND next_run_at <= $1
ORDER BY next_run_at ASC, id ASC
LIMIT 50;

-- name: ClaimDueAutopilot :one
UPDATE autopilots
SET next_run_at = @next_run_at, updated_at = @updated_at
WHERE id = @id AND enabled AND trigger_kind = 'schedule' AND next_run_at = @expected_next_run_at
RETURNING *;

-- name: RecordAutopilotExecution :exec
UPDATE autopilots
SET last_run_at = @last_run_at, run_count = run_count + 1, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id;

-- name: CreateAutopilotRun :one
INSERT INTO autopilot_runs (
    workspace_id, autopilot_id, source, status, issue_id, issue_identifier, error_message, created_at
) VALUES (
    @workspace_id, @autopilot_id, @source, @status, @issue_id, @issue_identifier, @error_message, @created_at
)
RETURNING *;

-- name: ListAutopilotRuns :many
SELECT * FROM autopilot_runs
WHERE workspace_id = @workspace_id AND autopilot_id = @autopilot_id
ORDER BY created_at DESC, id DESC
LIMIT @page_size;
