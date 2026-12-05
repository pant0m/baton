-- name: GetOAuthIdentity :one
SELECT * FROM oauth_identities
WHERE provider = @provider
  AND subject = @subject;

-- name: UpsertOAuthIdentity :one
INSERT INTO oauth_identities (provider, subject, user_id, email, created_at)
VALUES (@provider, @subject, @user_id, @email, @created_at)
ON CONFLICT (provider, subject) DO UPDATE
SET email = excluded.email, user_id = excluded.user_id
RETURNING *;
