SET LOCAL lock_timeout = '10s';
ALTER TABLE runs
    DROP COLUMN IF EXISTS failed_changed_files,
    DROP COLUMN IF EXISTS evidence_checks,
    DROP COLUMN IF EXISTS evidence;
