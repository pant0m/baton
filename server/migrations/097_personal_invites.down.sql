-- Older servers treat a revoked invitation as closed.
UPDATE workspace_invites SET revoked_at = declined_at
WHERE declined_at IS NOT NULL AND revoked_at IS NULL;

DROP INDEX workspace_invites_lower_email_idx;
ALTER TABLE workspace_invites DROP COLUMN declined_at;
