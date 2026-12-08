-- name: ConnectedProjectReaders :many
SELECT m.user_id FROM members m
JOIN projects p ON p.workspace_id = m.workspace_id AND p.id = @project_id
WHERE m.workspace_id = @workspace_id AND m.user_id = ANY(@user_ids::uuid[])
  AND ((m.role <> 'guest' AND (m.role = 'owner' OR p.visibility = 'workspace'
      OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
      OR (p.lead_type = 'member' AND p.lead_id = m.user_id)))
    OR EXISTS (SELECT 1 FROM project_members pm WHERE pm.workspace_id = p.workspace_id
        AND pm.project_id = p.id AND pm.user_id = m.user_id));

-- name: CountProjectContents :one
SELECT (SELECT count(*) FROM issues i WHERE i.workspace_id = @workspace_id AND i.project_id = @project_id::uuid) AS tasks,
       (SELECT count(*) FROM docs d WHERE d.workspace_id = @workspace_id AND d.project_id = @project_id::uuid) AS docs;

-- name: ListProjects :many
SELECT p.id, p.workspace_id, p.name, p.icon, p.status, p.priority, p.visibility, p.lead_type, p.lead_id,
    p.start_date, p.target_date, p.workflow_id, p.folder_id, p.creator_type, p.creator_id, p.created_at, p.updated_at,
    p.archived_at, p.archived_by,
    (SELECT count(*) FROM project_members pm WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id)::bigint AS member_count
FROM projects p
WHERE p.workspace_id = @workspace_id
    AND (
        NOT @filter_viewer::boolean
        OR p.id = sqlc.narg(always_visible_project_id)::uuid
        OR (NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest') AND (p.visibility = 'workspace'
        OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
        OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
        OR EXISTS (
            SELECT 1 FROM project_members pm
            WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
        )
    )
ORDER BY p.created_at DESC, p.id LIMIT @page_size;

-- name: GetProject :one
SELECT * FROM projects WHERE workspace_id = $1 AND id = $2;

-- name: LockProjectForWrite :one
SELECT * FROM projects WHERE workspace_id = $1 AND id = $2 FOR UPDATE;

-- name: CreateProject :one
INSERT INTO projects (
    workspace_id, name, icon, description, status, priority, visibility, lead_type, lead_id,
    start_date, target_date, workflow_id, folder_id, creator_type, creator_id, created_at, updated_at
) VALUES (
    @workspace_id, @name, @icon, @description, @status, @priority, @visibility, @lead_type, @lead_id,
    @start_date, @target_date, @workflow_id, @folder_id, @creator_type, @creator_id, @created_at, @created_at
)
RETURNING *;

-- name: UpdateProject :one
UPDATE projects SET name = @name, icon = @icon, description = @description,
    status = @status, priority = @priority, visibility = @visibility, lead_type = @lead_type, lead_id = @lead_id,
    start_date = @start_date, target_date = @target_date, folder_id = @folder_id, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ArchiveProject :one
UPDATE projects SET archived_at = @archived_at, archived_by = @archived_by, updated_at = @archived_at
WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NULL
RETURNING *;

-- name: RestoreProject :one
UPDATE projects SET archived_at = NULL, archived_by = NULL, updated_at = @updated_at
WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NOT NULL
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
UPDATE projects SET workflow_id = @workflow_id, updated_at = @updated_at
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
    AND (
        NOT @filter_viewer::boolean
        OR p.id = sqlc.narg(always_visible_project_id)::uuid
        OR (NOT EXISTS (SELECT 1 FROM members gm WHERE gm.workspace_id = @workspace_id AND gm.user_id = @viewer_user_id::uuid AND gm.role = 'guest') AND (p.visibility = 'workspace'
        OR (p.creator_type = 'member' AND p.creator_id = @viewer_user_id::uuid)
        OR COALESCE(p.lead_type = 'member' AND p.lead_id = @viewer_user_id::uuid, FALSE)))
        OR EXISTS (
            SELECT 1 FROM project_members pm
            WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = @viewer_user_id::uuid
        )
    )
ORDER BY pr.created_at DESC, pr.id DESC
LIMIT @page_size;

-- name: CountProjectMembers :one
SELECT count(*)::bigint FROM project_members
WHERE workspace_id = @workspace_id AND project_id = @project_id;

-- name: GetProjectMemberRole :one
SELECT role FROM project_members
WHERE workspace_id = @workspace_id AND project_id = @project_id AND user_id = @user_id;

-- name: ListProjectMembers :many
SELECT
    pm.project_id, pm.user_id, pm.role,
    COALESCE(u.name, '') AS name,
    COALESCE(u.email, '') AS email,
    COALESCE(u.avatar, '') AS avatar,
    pm.added_by, pm.created_at
FROM project_members pm
JOIN users u ON u.id = pm.user_id
WHERE pm.workspace_id = @workspace_id AND pm.project_id = @project_id
ORDER BY CASE WHEN pm.role = 'lead' THEN 0 ELSE 1 END, pm.created_at ASC, pm.user_id ASC;

-- name: UpsertProjectMember :one
INSERT INTO project_members (
    workspace_id, project_id, user_id, role, added_by, created_at
) VALUES (
    @workspace_id, @project_id, @user_id, @role, @added_by, @created_at
)
ON CONFLICT (project_id, user_id) DO UPDATE SET
    role = excluded.role
RETURNING *;

-- name: RemoveProjectMember :execrows
DELETE FROM project_members
WHERE workspace_id = @workspace_id AND project_id = @project_id AND user_id = @user_id;

-- name: DeleteProjectMembersByProject :exec
DELETE FROM project_members
WHERE workspace_id = @workspace_id AND project_id = @project_id;

-- name: DeleteProjectMembersByUser :exec
DELETE FROM project_members
WHERE workspace_id = @workspace_id AND user_id = @user_id;

-- name: ListMemberProjectIDs :many
SELECT project_id FROM project_members
WHERE workspace_id = @workspace_id AND user_id = @user_id
ORDER BY project_id;

-- name: LockProjectsForShare :many
SELECT id FROM projects
WHERE workspace_id = @workspace_id AND id = ANY(@ids::uuid[])
ORDER BY id FOR SHARE;

-- name: RemoveMemberProjectsExcept :exec
DELETE FROM project_members
WHERE workspace_id = @workspace_id AND user_id = @user_id AND NOT (project_id = ANY(@keep_ids::uuid[]));

-- name: AddMemberProjects :exec
INSERT INTO project_members (workspace_id, project_id, user_id, role, added_by, created_at)
SELECT @workspace_id, project_id, @user_id, 'member', @added_by, @created_at
FROM unnest(@project_ids::uuid[]) AS project_id
ON CONFLICT (project_id, user_id) DO NOTHING;

-- name: CountMemberProjects :one
SELECT count(*)::bigint FROM project_members
WHERE workspace_id = @workspace_id AND user_id = @user_id;
