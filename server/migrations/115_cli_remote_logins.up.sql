SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE cli_remote_logins (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code_sha256         BYTEA NOT NULL UNIQUE,
    poll_secret_sha256  BYTEA NOT NULL,
    device_name         TEXT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'approved', 'consumed', 'cancelled')),
    approved_by_user_id UUID,
    approved_session_id UUID,
    expires_at          TIMESTAMPTZ NOT NULL,
    approved_at         TIMESTAMPTZ,
    resolved_at         TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT cli_remote_logins_approved_fields_check CHECK (
        (status IN ('pending', 'cancelled') AND approved_by_user_id IS NULL AND approved_session_id IS NULL)
        OR (status IN ('approved', 'consumed', 'cancelled') AND approved_by_user_id IS NOT NULL AND approved_session_id IS NOT NULL)
    )
);

CREATE INDEX idx_cli_remote_logins_expires_at
    ON cli_remote_logins (expires_at);

CREATE INDEX idx_cli_remote_logins_approved_user
    ON cli_remote_logins (approved_by_user_id, id)
    WHERE status = 'approved';
