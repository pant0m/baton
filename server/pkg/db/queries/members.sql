-- name: CreateMember :one
INSERT INTO members (workspace_id, user_id, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetMember :one
SELECT m.* FROM members m JOIN workspaces w ON w.id = m.workspace_id AND w.deleted_at IS NULL
WHERE m.workspace_id = $1 AND m.user_id = $2;

-- name: GetDeliveryFallbackOwner :one
SELECT user_id FROM members WHERE workspace_id = $1 AND role = 'owner'
ORDER BY created_at, user_id LIMIT 1;

-- name: ListWorkspaceOwnerUserIDs :many
SELECT user_id FROM members WHERE workspace_id = $1 AND role = 'owner'
ORDER BY created_at, user_id;

-- name: GetMemberInterfaceLanguage :one
SELECT u.interface_language
FROM members m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND m.user_id = @user_id;

-- name: GetWorkspaceInterfaceLanguage :one
SELECT u.interface_language
FROM members m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND m.role = 'owner'
ORDER BY m.created_at, m.user_id LIMIT 1;

-- name: ListWorkspaceMembers :many
SELECT m.user_id, u.name, u.email, u.avatar, m.role, m.created_at,
    (CASE WHEN m.role = 'guest' THEN (
        SELECT count(*) FROM project_members pm WHERE pm.workspace_id = m.workspace_id AND pm.user_id = m.user_id
            AND (sqlc.narg(guest_id)::uuid IS NULL OR EXISTS (SELECT 1 FROM project_members mine
                WHERE mine.workspace_id = pm.workspace_id AND mine.project_id = pm.project_id AND mine.user_id = sqlc.narg(guest_id)))
    ) ELSE 0 END)::bigint AS project_count
FROM members m
JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND (sqlc.narg(guest_id)::uuid IS NULL OR m.role <> 'guest' OR m.user_id = sqlc.narg(guest_id) OR EXISTS (
    SELECT 1 FROM project_members mine JOIN project_members other ON other.workspace_id = mine.workspace_id AND other.project_id = mine.project_id
    WHERE mine.workspace_id = m.workspace_id AND mine.user_id = sqlc.narg(guest_id) AND other.user_id = m.user_id
))
    AND (@search::text = '' OR strpos(lower(u.name), lower(@search)) > 0
        OR (@search_email::boolean AND strpos(lower(u.email), lower(@search)) > 0))
    AND (@member_group::text = '' OR (@member_group = 'guests') = (m.role = 'guest'))
ORDER BY lower(u.name), m.user_id
LIMIT sqlc.arg(limit_rows);

-- name: ListWorkspaceMemberUserIDs :many
SELECT user_id FROM members
WHERE workspace_id = @workspace_id AND user_id = ANY(@user_ids::uuid[]);

-- name: ListShareableMemberUserIDs :many
SELECT user_id FROM members
WHERE workspace_id = @workspace_id AND role <> 'guest' AND user_id = ANY(@user_ids::uuid[]);

-- name: LockActiveMemberForShare :one
SELECT user_id FROM members WHERE workspace_id = @workspace_id AND user_id = @user_id FOR SHARE;

-- name: LockWorkspaceMemberForUpdate :one
SELECT * FROM members WHERE workspace_id = @workspace_id AND user_id = @user_id FOR UPDATE;

-- name: LockWorkspaceMembersForUpdate :many
SELECT * FROM members
WHERE workspace_id = $1
ORDER BY id ASC
FOR UPDATE;

-- name: UpdateMemberRole :one
UPDATE members
SET role = $3
WHERE workspace_id = $1 AND user_id = $2
RETURNING *;

-- name: DeleteMember :execrows
DELETE FROM members
WHERE workspace_id = $1 AND user_id = $2;

-- name: LockPinMember :one
SELECT user_id FROM members
WHERE workspace_id = $1 AND user_id = $2
FOR UPDATE;

-- name: LockAgentShareRecipients :many
SELECT user_id FROM members WHERE workspace_id = @workspace_id AND user_id = ANY(@user_ids::uuid[])
ORDER BY id FOR SHARE;

-- name: GetMemberProfile :one
SELECT m.user_id, u.name, u.email, u.avatar, m.role, m.created_at
FROM members m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND m.user_id = @user_id;

-- Ending a membership locks the account first, so two departures of one
-- account agree on whether any membership is left.
-- name: LockUserForMembershipEnd :one
SELECT id FROM users WHERE id = @id FOR NO KEY UPDATE;

-- name: ListActiveMembershipWorkspaces :many
SELECT m.workspace_id FROM members m
JOIN workspaces w ON w.id = m.workspace_id AND w.deleted_at IS NULL
WHERE m.user_id = @user_id
ORDER BY m.workspace_id;

-- The target's and the actor's rows in every active workspace of the target.
-- name: LockSignOutMemberships :many
SELECT m.workspace_id, m.user_id, m.role FROM members m
JOIN workspaces w ON w.id = m.workspace_id AND w.deleted_at IS NULL
WHERE m.user_id IN (@target_id::uuid, @actor_id::uuid)
  AND m.workspace_id IN (SELECT t.workspace_id FROM members t WHERE t.user_id = @target_id::uuid)
ORDER BY m.id
FOR NO KEY UPDATE OF m;
