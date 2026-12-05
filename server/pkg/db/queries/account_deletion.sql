-- name: LockUserForAccountDeletion :one
SELECT * FROM users WHERE id = @id FOR UPDATE;

-- name: ListAccountDeletionWorkspaces :many
SELECT w.id, w.name, w.slug, m.role,
    (SELECT count(*) FROM members c WHERE c.workspace_id = w.id)::integer AS member_count,
    (SELECT count(*) FROM members o WHERE o.workspace_id = w.id AND o.role = 'owner')::integer AS owner_count
FROM members m
JOIN workspaces w ON w.id = m.workspace_id AND w.deleted_at IS NULL
WHERE m.user_id = @user_id
ORDER BY w.created_at, w.id;

-- name: LockAccountDeletionMemberships :many
SELECT m.workspace_id FROM members m
JOIN workspaces w ON w.id = m.workspace_id AND w.deleted_at IS NULL
WHERE m.user_id = @user_id
ORDER BY m.id
FOR UPDATE OF m;

-- name: LockAccountDeletionWorkspaces :many
SELECT id FROM workspaces
WHERE id = ANY(@ids::uuid[]) AND deleted_at IS NULL
ORDER BY id
FOR UPDATE;

-- The users row lock serializes every read and write of a pending code.
-- name: GetAccountDeletionCode :one
SELECT * FROM account_deletion_codes WHERE user_id = @user_id;

-- name: UpsertAccountDeletionCode :exec
INSERT INTO account_deletion_codes (user_id, code_hash, attempts, sent_at, expires_at)
VALUES (@user_id, @code_hash, 0, @sent_at, @expires_at)
ON CONFLICT (user_id) DO UPDATE
SET code_hash = excluded.code_hash, attempts = 0, sent_at = excluded.sent_at, expires_at = excluded.expires_at;

-- name: IncrementAccountDeletionCodeAttempts :exec
UPDATE account_deletion_codes SET attempts = attempts + 1 WHERE user_id = @user_id;

-- name: DeleteAccountDeletionCode :exec
DELETE FROM account_deletion_codes WHERE user_id = @user_id;

-- name: DeletePinsForDepartingUser :exec
DELETE FROM pins WHERE workspace_id = ANY(@workspace_ids::uuid[]) AND user_id = @user_id;

-- name: DeleteIssueViewsForDepartingUser :many
DELETE FROM issue_views WHERE workspace_id = ANY(@workspace_ids::uuid[]) AND owner_id = @owner_id
    AND (NOT shared OR @include_shared::boolean)
RETURNING workspace_id, id, shared;

-- name: DeletePrivateQuickActionsForDepartingUser :exec
DELETE FROM quick_actions
WHERE workspace_id = ANY(@workspace_ids::uuid[]) AND created_by = @created_by AND visibility = 'private';

-- name: PauseAutopilotsForDepartingUser :many
UPDATE autopilots SET enabled = FALSE, next_run_at = NULL, updated_at = @updated_at
WHERE workspace_id = ANY(@workspace_ids::uuid[]) AND created_by = @created_by AND enabled
RETURNING workspace_id, id;

-- name: TombstoneUser :execrows
UPDATE users
SET deleted_at = @deleted_at, email = @email, name = @name, about_me = '', avatar = '',
    timezone = NULL, interface_language = '', notification_preferences = '{}'::jsonb
WHERE id = @id AND deleted_at IS NULL;

-- name: DeleteUserSessionsForUser :exec
DELETE FROM user_sessions WHERE user_id = @user_id;

-- name: DeleteAccessTokensForUser :exec
DELETE FROM access_tokens WHERE user_id = @user_id;

-- name: DeleteOAuthIdentitiesForUser :exec
DELETE FROM oauth_identities WHERE user_id = @user_id;
