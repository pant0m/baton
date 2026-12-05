-- name: CreateWorkspaceInvite :one
INSERT INTO workspace_invites (
    workspace_id, email, role, token_hash, token_prefix, invited_by, max_uses, use_count, expires_at, created_at, project_ids
) VALUES (
    @workspace_id, @email, @role, @token_hash, @token_prefix, @invited_by, sqlc.narg(max_uses), 0, @expires_at, @created_at, @project_ids::uuid[]
)
RETURNING *;

-- name: ListWorkspaceInvites :many
SELECT
    i.id, i.workspace_id, i.email, i.role, i.token_prefix, i.invited_by,
    COALESCE(u.name, '') AS inviter_name,
    i.max_uses, i.use_count,
    i.expires_at, i.accepted_by, i.accepted_at, i.revoked_at, i.created_at, i.project_ids
FROM workspace_invites i
LEFT JOIN users u ON u.id = i.invited_by
WHERE i.workspace_id = @workspace_id
ORDER BY i.created_at DESC, i.id DESC
LIMIT @limit_rows;

-- name: GetWorkspaceInviteByTokenHash :one
SELECT
    i.id, i.workspace_id, i.email, i.role, i.token_prefix, i.invited_by,
    COALESCE(u.name, '') AS inviter_name,
    w.name AS workspace_name,
    w.slug AS workspace_slug,
    i.max_uses, i.use_count,
    i.expires_at, i.accepted_by, i.accepted_at, i.revoked_at, i.created_at
FROM workspace_invites i
JOIN workspaces w ON w.id = i.workspace_id AND w.deleted_at IS NULL
LEFT JOIN users u ON u.id = i.invited_by
WHERE i.token_hash = @token_hash;

-- name: LockWorkspaceInviteByTokenHash :one
SELECT * FROM workspace_invites
WHERE token_hash = @token_hash AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = workspace_invites.workspace_id AND deleted_at IS NULL)
FOR UPDATE;

-- name: RecordWorkspaceInviteUse :one
UPDATE workspace_invites
SET use_count = @use_count,
    accepted_by = sqlc.narg(accepted_by),
    accepted_at = sqlc.narg(accepted_at)
WHERE id = @id AND revoked_at IS NULL
RETURNING *;

-- name: RevokeWorkspaceInvite :one
UPDATE workspace_invites
SET revoked_at = @revoked_at
WHERE workspace_id = @workspace_id AND id = @id AND revoked_at IS NULL AND accepted_at IS NULL
RETURNING *;

-- name: HasPendingWorkspaceInviteForEmail :one
SELECT EXISTS(
    SELECT 1 FROM workspace_invites
    WHERE EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = workspace_invites.workspace_id AND deleted_at IS NULL) AND lower(email) = lower(@email)
        AND email <> ''
        AND accepted_at IS NULL
        AND revoked_at IS NULL
        AND expires_at > @now
        AND (max_uses IS NULL OR use_count < max_uses)
)::boolean;
