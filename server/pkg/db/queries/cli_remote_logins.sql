-- name: CreateCLIRemoteLogin :one
INSERT INTO cli_remote_logins (
    code_sha256, poll_secret_sha256, device_name, expires_at, created_at
) VALUES (
    @code_sha256, @poll_secret_sha256, @device_name, @expires_at, @created_at
)
RETURNING *;

-- name: DeleteExpiredCLIRemoteLogins :exec
WITH candidate AS (
    SELECT r.id FROM cli_remote_logins r
    WHERE r.expires_at < @cutoff
    ORDER BY r.expires_at ASC, r.id ASC
    LIMIT 100
), locked AS (
    SELECT l.id FROM cli_remote_logins l
    WHERE l.id IN (SELECT candidate.id FROM candidate)
    ORDER BY l.id ASC
    FOR UPDATE
)
DELETE FROM cli_remote_logins d
USING locked
WHERE d.id = locked.id;

-- name: GetCLIRemoteLoginByCodeHash :one
SELECT * FROM cli_remote_logins
WHERE code_sha256 = @code_sha256;

-- name: LockCLIRemoteLoginByCodeHash :one
SELECT * FROM cli_remote_logins
WHERE code_sha256 = @code_sha256
FOR UPDATE;

-- name: ApproveCLIRemoteLogin :one
UPDATE cli_remote_logins
SET status = 'approved',
    approved_by_user_id = @user_id,
    approved_session_id = @session_id,
    approved_at = @now
WHERE id = @id
  AND status = 'pending'
  AND expires_at > @now
RETURNING *;

-- name: CancelCLIRemoteLogin :execrows
UPDATE cli_remote_logins
SET status = 'cancelled',
    resolved_at = @now
WHERE id = @id
  AND status IN ('pending', 'approved');

-- name: ConsumeCLIRemoteLogin :execrows
UPDATE cli_remote_logins
SET status = 'consumed',
    resolved_at = @now
WHERE id = @id
  AND status = 'approved'
  AND expires_at > @now;

-- name: CancelApprovedCLIRemoteLoginsForUser :exec
WITH target AS (
    SELECT r.id FROM cli_remote_logins r
    WHERE r.approved_by_user_id = @user_id
      AND r.status = 'approved'
    ORDER BY r.id ASC
    FOR UPDATE
)
UPDATE cli_remote_logins u
SET status = 'cancelled',
    resolved_at = @now
FROM target
WHERE u.id = target.id;

-- name: CancelApprovedCLIRemoteLoginsForSession :exec
WITH target AS (
    SELECT r.id FROM cli_remote_logins r
    WHERE r.approved_session_id = @session_id
      AND r.status = 'approved'
    ORDER BY r.id ASC
    FOR UPDATE
)
UPDATE cli_remote_logins u
SET status = 'cancelled',
    resolved_at = @now
FROM target
WHERE u.id = target.id;

-- name: CancelApprovedCLIRemoteLoginsForOtherSessions :exec
WITH target AS (
    SELECT r.id FROM cli_remote_logins r
    WHERE r.approved_by_user_id = @user_id
      AND r.status = 'approved'
      AND (r.approved_session_id IS NULL OR r.approved_session_id <> @keep_session_id)
    ORDER BY r.id ASC
    FOR UPDATE
)
UPDATE cli_remote_logins u
SET status = 'cancelled',
    resolved_at = @now
FROM target
WHERE u.id = target.id;
