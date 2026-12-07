-- name: CreateDaemonSetupToken :one
INSERT INTO daemon_setup_tokens (
    workspace_id, user_id, token_hash, token_prefix, expires_at, created_at
) VALUES (
    @workspace_id, @user_id, @token_hash, @token_prefix, @expires_at, @created_at
)
RETURNING *;

-- name: GetDaemonSetupTokenByHash :one
SELECT * FROM daemon_setup_tokens
WHERE token_hash = @token_hash AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = daemon_setup_tokens.workspace_id AND deleted_at IS NULL);

-- name: ConsumeDaemonSetupToken :one
UPDATE daemon_setup_tokens
SET used_at = @now
WHERE token_hash = @token_hash AND EXISTS (SELECT 1 FROM workspaces WHERE workspaces.id = daemon_setup_tokens.workspace_id AND deleted_at IS NULL)
    AND used_at IS NULL
    AND expires_at > @now
RETURNING *;

-- name: DeleteUnusedDaemonSetupTokensForUser :exec
DELETE FROM daemon_setup_tokens
WHERE workspace_id = ANY(@workspace_ids::uuid[])
  AND user_id = @user_id
  AND used_at IS NULL;
