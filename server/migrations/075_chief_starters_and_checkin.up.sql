ALTER TABLE agents
    ADD COLUMN conversation_starters jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD CONSTRAINT agents_conversation_starters_array CHECK (jsonb_typeof(conversation_starters) = 'array');

DROP INDEX IF EXISTS agents_one_chief_per_workspace_idx;
CREATE UNIQUE INDEX agents_one_chief_per_workspace_idx
    ON agents (workspace_id)
    WHERE is_chief_of_staff = TRUE;

ALTER TABLE runs
    ADD COLUMN silent_checkin_at timestamptz,
    ADD COLUMN silent_checkin_note text NOT NULL DEFAULT '',
    ADD CONSTRAINT runs_silent_checkin_note_requires_time CHECK (silent_checkin_at IS NOT NULL OR silent_checkin_note = '');

ALTER TABLE wakeups
    ADD COLUMN last_checkin_at timestamptz,
    ADD COLUMN last_checkin_note text NOT NULL DEFAULT '';
