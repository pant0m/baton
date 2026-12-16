-- name: CreateUserSession :one
INSERT INTO user_sessions (
    user_id, auth_method, user_agent, ip_address, created_at, last_seen_at, expires_at, oidc_id_token
) VALUES (
    @user_id, @auth_method, @user_agent, @ip_address, @created_at, @last_seen_at, @expires_at, sqlc.narg(oidc_id_token)
)
RETURNING *;

-- name: GetActiveUserSession :one
SELECT * FROM user_sessions
WHERE id = @id
  AND user_id = @user_id
  AND revoked_at IS NULL
  AND expires_at > @now;

-- name: LockActiveUserSession :one
SELECT s.* FROM user_sessions s
JOIN users u ON u.id = s.user_id AND u.deleted_at IS NULL
WHERE s.id = @id
  AND s.user_id = @user_id
  AND s.revoked_at IS NULL
  AND s.expires_at > @now
FOR UPDATE OF s;

-- name: TouchUserSession :exec
UPDATE user_sessions
SET last_seen_at = @last_seen_at,
    expires_at = GREATEST(expires_at, @expires_at)
WHERE id = @id
  AND user_id = @user_id
  AND revoked_at IS NULL;

-- name: ListActiveUserSessions :many
SELECT * FROM user_sessions
WHERE user_id = @user_id
  AND revoked_at IS NULL
  AND expires_at > @now
ORDER BY created_at DESC, id DESC;

-- name: RevokeUserSession :execrows
UPDATE user_sessions
SET revoked_at = @revoked_at, oidc_id_token = NULL
WHERE id = @id
  AND user_id = @user_id
  AND revoked_at IS NULL;

-- name: RevokeOtherUserSessions :execrows
UPDATE user_sessions
SET revoked_at = @revoked_at, oidc_id_token = NULL
WHERE user_id = @user_id
  AND (@keep_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR id <> @keep_id)
  AND revoked_at IS NULL
  AND expires_at > @now;

-- name: RevokeAllUserSessions :execrows
UPDATE user_sessions
SET revoked_at = @revoked_at, oidc_id_token = NULL
WHERE user_id = @user_id
  AND revoked_at IS NULL;

-- Signing out reads the ID token it clears, for the provider's sign-out.
-- name: EndUserSession :one
UPDATE user_sessions s
SET revoked_at = @revoked_at, oidc_id_token = NULL
FROM (
    SELECT u.id, u.oidc_id_token FROM user_sessions u
    WHERE u.id = @id AND u.user_id = @user_id AND u.revoked_at IS NULL
    FOR UPDATE
) old
WHERE s.id = old.id
RETURNING s.auth_method, old.oidc_id_token;
