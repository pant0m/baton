-- name: CreateUserSession :one
INSERT INTO user_sessions (
    user_id, auth_method, user_agent, ip_address, created_at, last_seen_at, expires_at
) VALUES (
    @user_id, @auth_method, @user_agent, @ip_address, @created_at, @last_seen_at, @expires_at
)
RETURNING *;

-- name: GetActiveUserSession :one
SELECT * FROM user_sessions
WHERE id = @id
  AND user_id = @user_id
  AND revoked_at IS NULL
  AND expires_at > @now;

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
SET revoked_at = @revoked_at
WHERE id = @id
  AND user_id = @user_id
  AND revoked_at IS NULL;

-- name: RevokeOtherUserSessions :execrows
UPDATE user_sessions
SET revoked_at = @revoked_at
WHERE user_id = @user_id
  AND (@keep_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR id <> @keep_id)
  AND revoked_at IS NULL
  AND expires_at > @now;

-- name: RevokeAllUserSessions :execrows
UPDATE user_sessions
SET revoked_at = @revoked_at
WHERE user_id = @user_id
  AND revoked_at IS NULL;
