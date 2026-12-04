-- Run-only autopilots: run inside a dedicated private chat between the creator and assigned agent
-- instead of creating a board issue. Zero foreign keys and zero cascades.

ALTER TABLE autopilots
    ADD COLUMN execution_mode text NOT NULL DEFAULT 'create_issue',
    ADD CONSTRAINT autopilots_execution_mode_check CHECK (execution_mode IN ('create_issue', 'run_only')),
    ADD COLUMN run_chat_id uuid;

CREATE INDEX autopilots_workspace_run_chat_idx
    ON autopilots (workspace_id, run_chat_id) WHERE run_chat_id IS NOT NULL;

ALTER TABLE autopilot_runs
    ADD COLUMN chat_id uuid,
    ADD COLUMN run_id uuid,
    ADD CONSTRAINT autopilot_runs_target_check CHECK (
        NOT (issue_id IS NOT NULL AND (chat_id IS NOT NULL OR run_id IS NOT NULL))
        AND (chat_id IS NULL) = (run_id IS NULL)
    );

ALTER TABLE chat_messages
    DROP CONSTRAINT IF EXISTS chat_messages_author_type_check,
    ADD CONSTRAINT chat_messages_author_type_check CHECK (author_type IN ('member', 'agent', 'autopilot'));

ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency',
        'children_completed', 'failover', 'wakeup',
        'peer_ask', 'peer_reply', 'checkpoint_continue',
        'autopilot'
    ));
