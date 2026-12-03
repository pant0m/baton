ALTER TABLE wakeups
    DROP COLUMN IF EXISTS last_checkin_note,
    DROP COLUMN IF EXISTS last_checkin_at;

ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_silent_checkin_note_requires_time,
    DROP COLUMN IF EXISTS silent_checkin_note,
    DROP COLUMN IF EXISTS silent_checkin_at;

DROP INDEX IF EXISTS agents_one_chief_per_workspace_idx;
CREATE UNIQUE INDEX agents_one_chief_per_workspace_idx
    ON agents (workspace_id)
    WHERE is_chief_of_staff = TRUE AND archived_at IS NULL;

ALTER TABLE agents
    DROP CONSTRAINT IF EXISTS agents_conversation_starters_array,
    DROP COLUMN IF EXISTS conversation_starters;
