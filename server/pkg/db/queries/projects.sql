-- name: ListProjects :many
SELECT id, workspace_id, name, icon, status, priority, lead_type, lead_id,
    start_date, target_date, workflow_id, creator_type, creator_id, created_at, updated_at
FROM projects WHERE workspace_id = $1
ORDER BY created_at DESC, id LIMIT @page_size;

-- name: GetProject :one
SELECT * FROM projects WHERE workspace_id = $1 AND id = $2;

-- name: LockProjectForWrite :one
SELECT * FROM projects WHERE workspace_id = $1 AND id = $2 FOR UPDATE;

-- name: CreateProject :one
INSERT INTO projects (
    workspace_id, name, icon, description, status, priority, lead_type, lead_id,
    start_date, target_date, workflow_id, creator_type, creator_id, created_at, updated_at
) VALUES (
    @workspace_id, @name, @icon, @description, @status, @priority, @lead_type, @lead_id,
    @start_date, @target_date, sqlc.narg(workflow_id), @creator_type, @creator_id, @created_at, @created_at
)
RETURNING *;

-- name: UpdateProject :one
UPDATE projects SET name = @name, icon = @icon, description = @description,
    status = @status, priority = @priority, lead_type = @lead_type, lead_id = @lead_id,
    start_date = @start_date, target_date = @target_date, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteProject :exec
DELETE FROM projects WHERE workspace_id = $1 AND id = $2;

-- name: IsWorkflowUsedByProject :one
SELECT EXISTS (
    SELECT 1 FROM projects p WHERE p.workspace_id = $1 AND p.workflow_id = $2
    UNION ALL
    SELECT 1 FROM issue_types t WHERE t.workspace_id = $1 AND t.workflow_id = $2
);

-- name: ListProjectResources :many
SELECT * FROM project_resources WHERE workspace_id = $1 AND project_id = $2
ORDER BY position, id LIMIT @page_size;

-- name: GetProjectResource :one
SELECT * FROM project_resources WHERE workspace_id = $1 AND project_id = $2 AND id = $3;

-- name: NextProjectResourcePosition :one
SELECT coalesce(max(position)::bigint + 1, 0)::bigint FROM project_resources
WHERE workspace_id = $1 AND project_id = $2;

-- name: AddProjectResource :one
INSERT INTO project_resources (
    workspace_id, project_id, kind, ref, label, position, verification_policy, created_by, created_at, updated_at
) VALUES (@workspace_id, @project_id, @kind, @ref, @label, @position, @verification_policy, @created_by, @created_at, @created_at)
RETURNING *;

-- name: UpdateProjectResource :one
UPDATE project_resources SET ref = @ref, label = @label, position = @position, verification_policy = @verification_policy, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND project_id = @project_id AND id = @id
RETURNING *;

-- name: RemoveProjectResource :execrows
DELETE FROM project_resources WHERE workspace_id = $1 AND project_id = $2 AND id = $3;

-- name: DeleteProjectResources :exec
DELETE FROM project_resources WHERE workspace_id = $1 AND project_id = $2;

-- name: SetProjectWorkflow :one
UPDATE projects SET workflow_id = sqlc.narg(workflow_id), updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: LockProjectsUsingWorkflow :many
SELECT id FROM projects
WHERE workspace_id = @workspace_id AND workflow_id = @workflow_id
ORDER BY id FOR UPDATE;

-- name: ListWorkspaceRepositories :many
SELECT pr.id, pr.project_id, p.name AS project_name, p.icon AS project_icon,
    pr.kind, pr.label, pr.ref, pr.created_at
FROM project_resources pr
JOIN projects p ON p.workspace_id = pr.workspace_id AND p.id = pr.project_id
WHERE pr.workspace_id = @workspace_id
    AND pr.kind IN ('repository', 'local_directory')
ORDER BY pr.created_at DESC, pr.id DESC
LIMIT @page_size;
