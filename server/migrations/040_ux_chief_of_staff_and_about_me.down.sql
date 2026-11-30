ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency'
    ));

ALTER TABLE users
    DROP COLUMN IF EXISTS about_me;

DROP INDEX IF EXISTS agents_one_chief_per_workspace_idx;

ALTER TABLE agents
    DROP COLUMN IF EXISTS is_chief_of_staff;
