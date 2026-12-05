ALTER TABLE workspace_invites ADD COLUMN declined_at timestamptz;

CREATE INDEX workspace_invites_lower_email_idx ON workspace_invites (lower(email)) WHERE email <> '';
