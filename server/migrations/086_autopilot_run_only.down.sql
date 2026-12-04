UPDATE runs SET trigger_kind = 'chat' WHERE trigger_kind = 'autopilot';

ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency',
        'children_completed', 'failover', 'wakeup',
        'peer_ask', 'peer_reply', 'checkpoint_continue'
    ));

UPDATE chat_messages m
SET author_type = 'member',
    author_id = COALESCE((SELECT c.owner_user_id FROM chats c WHERE c.workspace_id = m.workspace_id AND c.id = m.chat_id), m.author_id)
WHERE m.author_type = 'autopilot';

ALTER TABLE chat_messages
    DROP CONSTRAINT IF EXISTS chat_messages_author_type_check,
    ADD CONSTRAINT chat_messages_author_type_check CHECK (author_type IN ('member', 'agent'));

ALTER TABLE autopilot_runs
    DROP CONSTRAINT IF EXISTS autopilot_runs_target_check,
    DROP COLUMN IF EXISTS run_id,
    DROP COLUMN IF EXISTS chat_id;

DROP INDEX IF EXISTS autopilots_workspace_run_chat_idx;

ALTER TABLE autopilots
    DROP CONSTRAINT IF EXISTS autopilots_execution_mode_check,
    DROP COLUMN IF EXISTS run_chat_id,
    DROP COLUMN IF EXISTS execution_mode;
