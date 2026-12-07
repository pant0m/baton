-- name: CreateAccessToken :one
INSERT INTO access_tokens (user_id, name, token_hash, token_prefix, expires_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetUsableAccessTokenByHash :one
SELECT * FROM access_tokens
WHERE token_hash = sqlc.arg(token_hash)
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > sqlc.arg(now)::timestamptz);

-- name: ListAccessTokensForUser :many
SELECT * FROM access_tokens
WHERE user_id = $1
  AND revoked_at IS NULL
ORDER BY created_at DESC, id;

-- name: RevokeAccessToken :execrows
UPDATE access_tokens
SET revoked_at = now()
WHERE id = $1
  AND user_id = $2
  AND revoked_at IS NULL;

-- name: TouchAccessToken :exec
UPDATE access_tokens
SET last_used_at = now()
WHERE id = $1;

-- name: ExtendAccessToken :one
UPDATE access_tokens
SET expires_at = GREATEST(expires_at, sqlc.narg(expires_at)::timestamptz)
WHERE id = $1
  AND expires_at IS NOT NULL
RETURNING *;

-- name: RevokeAllAccessTokensForUser :execrows
UPDATE access_tokens
SET revoked_at = now()
WHERE user_id = $1
  AND revoked_at IS NULL;
