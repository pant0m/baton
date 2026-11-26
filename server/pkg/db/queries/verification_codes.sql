-- name: CreateVerificationCode :one
INSERT INTO verification_codes (email, code_hash, expires_at, created_at)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: InvalidateVerificationCodes :exec
UPDATE verification_codes
SET invalidated_at = now()
WHERE email = $1
  AND consumed_at IS NULL
  AND invalidated_at IS NULL;

-- name: GetLatestUsableVerificationCode :one
SELECT * FROM verification_codes
WHERE email = sqlc.arg(email)
  AND consumed_at IS NULL
  AND invalidated_at IS NULL
  AND expires_at > sqlc.arg(now)
ORDER BY created_at DESC
LIMIT 1
FOR UPDATE;

-- name: IncrementVerificationAttempts :exec
UPDATE verification_codes
SET attempts = attempts + 1
WHERE id = $1;

-- name: ConsumeVerificationCode :exec
UPDATE verification_codes
SET consumed_at = now()
WHERE id = $1;

-- name: LockVerificationCodeIssuance :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(email)::text, 0));

-- name: GetVerificationCodeIssuance :one
SELECT count(*) AS issued_count,
       coalesce(max(created_at), sqlc.arg(window_start)::timestamptz)::timestamptz AS latest
FROM verification_codes
WHERE email = sqlc.arg(email)
  AND created_at >= sqlc.arg(window_start);

-- name: GetVerificationCodeCreatedAt :one
SELECT created_at FROM verification_codes
WHERE email = sqlc.arg(email)
ORDER BY created_at DESC
LIMIT 1 OFFSET sqlc.arg(code_offset)::integer;
