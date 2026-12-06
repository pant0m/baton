SET LOCAL lock_timeout = '10s';

ALTER TABLE runs
    ADD COLUMN pending_completion_status_key text NOT NULL DEFAULT '';

CREATE INDEX idx_runs_pending_completion
    ON runs (workspace_id, id)
    WHERE status = 'completed' AND pending_completion_status_key <> '';
