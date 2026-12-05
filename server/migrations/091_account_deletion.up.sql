-- A deleted account stays as a tombstone row so the issues, comments and
-- documents it wrote keep a valid author.
ALTER TABLE users ADD COLUMN deleted_at timestamptz;

-- At most one pending account deletion code per account. Sign-in codes stay in
-- verification_codes, so neither kind of code can stand in for the other.
CREATE TABLE account_deletion_codes (
    user_id uuid PRIMARY KEY,
    code_hash text NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    sent_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);
