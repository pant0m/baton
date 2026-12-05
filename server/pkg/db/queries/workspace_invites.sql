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
    i.expires_at, i.accepted_by, i.accepted_at, i.revoked_at, i.declined_at, i.created_at, i.project_ids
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
    i.expires_at, i.accepted_by, i.accepted_at, i.revoked_at, i.declined_at, i.created_at
FROM workspace_invites i
JOIN workspaces w ON w.id = i.workspace_id AND w.deleted_at IS NULL
LEFT JOIN users u ON u.id = i.invited_by
WHERE i.token_hash = @token_hash;

-- name: GetInviteRecipient :one
SELECT u.id, COALESCE(m.role, '') AS role
FROM users u
LEFT JOIN members m ON m.user_id = u.id AND m.workspace_id = @workspace_id
WHERE lower(u.email) = lower(@email::text);

-- name: WorkspaceHasPendingEmailInvite :one
SELECT EXISTS (
    SELECT 1 FROM workspace_invites
    WHERE workspace_id = @workspace_id AND email <> '' AND lower(email) = lower(@email::text)
      AND accepted_at IS NULL AND revoked_at IS NULL AND declined_at IS NULL AND expires_at > @now
      AND (max_uses IS NULL OR use_count < max_uses)
)::boolean;

-- name: ListPersonalInvites :many
SELECT i.id, i.workspace_id, w.name AS workspace_name, w.slug AS workspace_slug, i.email, i.role,
       COALESCE(u.name, '') AS inviter_name, cardinality(i.project_ids)::int AS project_count,
       i.expires_at, i.created_at
FROM workspace_invites i
JOIN workspaces w ON w.id = i.workspace_id AND w.deleted_at IS NULL
LEFT JOIN users u ON u.id = i.invited_by
WHERE i.email <> '' AND lower(i.email) = lower(@email::text)
  AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.declined_at IS NULL AND i.expires_at > @now
  AND (i.max_uses IS NULL OR i.use_count < i.max_uses)
  AND NOT EXISTS (
      SELECT 1 FROM members m WHERE m.workspace_id = i.workspace_id AND m.user_id = @user_id
      AND m.role IN ('owner', 'admin', 'member')
  )
ORDER BY i.created_at DESC, i.id DESC;

-- name: GetPersonalInviteWorkspaceID :one
SELECT workspace_id FROM workspace_invites
WHERE id = @id AND email <> '' AND lower(email) = lower(@email::text);

-- name: LockWorkspaceInvitesForResponse :many
SELECT sqlc.embed(i), (i.email <> '' AND lower(i.email) = lower(@recipient_email::text))::boolean AS for_recipient
FROM workspace_invites i
WHERE i.workspace_id = @workspace_id AND (i.id = @id OR (
    @include_others::boolean AND i.email <> '' AND lower(i.email) = lower(@recipient_email::text)
    AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.declined_at IS NULL AND i.expires_at > @now
    AND (i.max_uses IS NULL OR i.use_count < i.max_uses)
))
ORDER BY i.id
FOR UPDATE;

-- name: RecordWorkspaceInviteUse :one
UPDATE workspace_invites
SET use_count = @use_count,
    accepted_by = sqlc.narg(accepted_by),
    accepted_at = sqlc.narg(accepted_at)
WHERE workspace_id = @workspace_id AND id = @id AND revoked_at IS NULL AND declined_at IS NULL
RETURNING *;

-- name: RevokeWorkspaceInvite :one
UPDATE workspace_invites
SET revoked_at = @revoked_at
WHERE workspace_id = @workspace_id AND id = @id AND revoked_at IS NULL AND accepted_at IS NULL AND declined_at IS NULL
RETURNING *;

-- name: DeclineWorkspaceInvite :exec
UPDATE workspace_invites SET declined_at = @declined_at
WHERE workspace_id = @workspace_id AND id = @id;

-- name: HasPendingWorkspaceInviteForEmail :one
SELECT EXISTS(
    SELECT 1 FROM workspace_invites
    WHERE EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = workspace_invites.workspace_id AND deleted_at IS NULL) AND lower(email) = lower(@email)
        AND email <> ''
        AND accepted_at IS NULL
        AND revoked_at IS NULL
        AND declined_at IS NULL
        AND expires_at > @now
        AND (max_uses IS NULL OR use_count < max_uses)
)::boolean;
