-- name: ListWorkflows :many
SELECT * FROM workflows
WHERE workspace_id = @workspace_id AND deleted_at IS NULL
    AND (sqlc.narg(workflow_id)::uuid IS NULL OR id = sqlc.narg(workflow_id))
ORDER BY is_default DESC, lower(name), id;

-- name: ListWorkflowSteps :many
SELECT sqlc.embed(ws), s.category
FROM workflow_steps ws
JOIN issue_statuses s ON s.workspace_id = ws.workspace_id AND s.key = ws.status_key
WHERE ws.workspace_id = @workspace_id AND ws.workflow_id = ANY(@workflow_ids::uuid[])
ORDER BY ws.workflow_id, ws.position;

-- name: CreateWorkflow :one
INSERT INTO workflows (workspace_id, name, description, is_default, created_by, created_at, updated_at)
VALUES (@workspace_id, @name, @description, @is_default, @created_by, @created_at, @created_at)
RETURNING *;

-- name: LockWorkflowForWrite :one
SELECT * FROM workflows
WHERE workspace_id = @workspace_id AND id = @id AND deleted_at IS NULL
FOR UPDATE;

-- name: UpdateWorkflow :one
UPDATE workflows SET name = @name, description = @description, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND deleted_at IS NULL
RETURNING *;

-- name: DeleteWorkflow :exec
UPDATE workflows SET deleted_at = @deleted_at, updated_at = @deleted_at
WHERE workspace_id = @workspace_id AND id = @id AND deleted_at IS NULL;

-- name: CreateWorkflowStep :exec
INSERT INTO workflow_steps (workspace_id, workflow_id, status_key, position, handler_type, handler_id, instructions, next_status_key, back_status_key, requires_review)
VALUES (@workspace_id, @workflow_id, @status_key, @position, @handler_type, @handler_id, @instructions, @next_status_key, @back_status_key, @requires_review);

-- name: DeleteWorkflowSteps :exec
DELETE FROM workflow_steps WHERE workspace_id = @workspace_id AND workflow_id = @workflow_id;

-- name: GetDefaultWorkflowID :one
SELECT id FROM workflows WHERE workspace_id = $1 AND is_default AND deleted_at IS NULL;

-- name: TouchDefaultWorkflow :one
UPDATE workflows SET updated_at = @updated_at
WHERE workspace_id = @workspace_id AND name = 'Default' AND deleted_at IS NULL
RETURNING id;

-- name: ClearDefaultWorkflow :exec
UPDATE workflows SET is_default = false, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND is_default AND deleted_at IS NULL;

-- name: SetWorkflowDefault :one
UPDATE workflows SET is_default = true, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND deleted_at IS NULL
RETURNING *;

-- name: RemoveDefaultWorkflowStep :exec
DELETE FROM workflow_steps
WHERE workspace_id = @workspace_id AND workflow_id = @workflow_id AND status_key = @status_key;

-- name: RefreshDefaultWorkflowSteps :exec
INSERT INTO workflow_steps (workspace_id, workflow_id, status_key, position, handler_type)
SELECT s.workspace_id, @workflow_id, s.key, row_number() OVER (
    ORDER BY CASE s.category WHEN 'unstarted' THEN 1 WHEN 'started' THEN 2 WHEN 'done' THEN 3 WHEN 'closed' THEN 4 END,
        s.position, s.key
) - 1, 'none'
FROM issue_statuses s
WHERE s.workspace_id = @workspace_id AND s.archived_at IS NULL
ON CONFLICT (workflow_id, status_key) DO UPDATE SET position = EXCLUDED.position
WHERE workflow_steps.workspace_id = EXCLUDED.workspace_id AND workflow_steps.position <> EXCLUDED.position;

-- name: IsStatusUsedByWorkflow :one
SELECT EXISTS (
    SELECT 1 FROM workflow_steps ws
    JOIN workflows w ON w.workspace_id = ws.workspace_id AND w.id = ws.workflow_id
    WHERE ws.workspace_id = @workspace_id AND ws.status_key = @status_key AND w.name <> 'Default' AND w.deleted_at IS NULL
);

-- name: ListWorkflowsUsingSquad :many
SELECT w.* FROM workflows w
WHERE w.workspace_id = @workspace_id AND w.deleted_at IS NULL AND EXISTS (
    SELECT 1 FROM workflow_steps ws
    WHERE ws.workspace_id = w.workspace_id AND ws.workflow_id = w.id
        AND ws.handler_type = 'squad' AND ws.handler_id = @squad_id
)
ORDER BY w.id FOR UPDATE;

-- name: TransferWorkflowStepSquadToAgent :execrows
UPDATE workflow_steps SET handler_type = 'agent', handler_id = @agent_id
WHERE workspace_id = @workspace_id AND workflow_id = @workflow_id AND handler_type = 'squad' AND handler_id = @squad_id;

-- name: ClearWorkflowStepSquad :execrows
UPDATE workflow_steps SET handler_type = 'none', handler_id = NULL
WHERE workspace_id = @workspace_id AND workflow_id = @workflow_id AND handler_type = 'squad' AND handler_id = @squad_id;
