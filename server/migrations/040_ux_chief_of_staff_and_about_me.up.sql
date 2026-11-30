ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS is_chief_of_staff BOOLEAN NOT NULL DEFAULT FALSE;

CREATE UNIQUE INDEX IF NOT EXISTS agents_one_chief_per_workspace_idx
    ON agents (workspace_id)
    WHERE is_chief_of_staff = TRUE AND archived_at IS NULL;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS about_me TEXT NOT NULL DEFAULT '';

ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency',
        'children_completed'
    ));
