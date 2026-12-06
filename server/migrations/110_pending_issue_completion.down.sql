SET LOCAL lock_timeout = '10s';

DROP INDEX IF EXISTS idx_runs_pending_completion;

ALTER TABLE runs
    DROP COLUMN IF EXISTS pending_completion_status_key;
