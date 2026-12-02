DROP TABLE IF EXISTS peer_asks;

UPDATE run_inputs
SET kind = 'initial_comment'
WHERE kind IN ('peer_ask', 'peer_reply');

ALTER TABLE run_inputs
    DROP CONSTRAINT IF EXISTS run_inputs_kind_check,
    ADD CONSTRAINT run_inputs_kind_check CHECK (kind IN (
        'initial_comment', 'coalesced_comment', 'followup_comment',
        'restart_comment', 'steer_comment', 'steer_chat'
    ));

UPDATE runs SET trigger_kind = 'mention' WHERE trigger_kind IN ('peer_ask', 'peer_reply');
UPDATE runs SET trigger_kind = 'followup' WHERE trigger_kind = 'checkpoint_continue';

ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency',
        'children_completed', 'failover', 'wakeup'
    ));

ALTER TABLE agent_issue_sessions
    DROP COLUMN IF EXISTS synced_description_sha,
    DROP COLUMN IF EXISTS synced_status_key,
    DROP COLUMN IF EXISTS synced_issue_seq;

ALTER TABLE runs
    DROP COLUMN IF EXISTS continuation_hop,
    DROP COLUMN IF EXISTS continuation_fresh_session,
    DROP COLUMN IF EXISTS continuation_summary,
    DROP COLUMN IF EXISTS context_seq;

DROP INDEX IF EXISTS comments_issue_seq_idx;

ALTER TABLE comments
    DROP COLUMN IF EXISTS issue_seq;

ALTER TABLE issues
    DROP COLUMN IF EXISTS activity_seq;

DELETE FROM agent_chat_sessions a
USING (
    SELECT chat_id, agent_id,
           row_number() OVER (PARTITION BY chat_id ORDER BY updated_at DESC, agent_id ASC) AS rn
    FROM agent_chat_sessions
) ranked
WHERE a.chat_id = ranked.chat_id
  AND a.agent_id = ranked.agent_id
  AND ranked.rn > 1;

ALTER TABLE agent_chat_sessions
    DROP CONSTRAINT agent_chat_sessions_pkey,
    DROP COLUMN IF EXISTS synced_turn_seq,
    ADD PRIMARY KEY (chat_id);

DROP INDEX IF EXISTS runs_active_chat_unique;
CREATE UNIQUE INDEX runs_active_chat_session_unique ON runs (workspace_id, agent_id, chat_id)
    WHERE chat_id IS NOT NULL AND status IN ('claimed', 'running');
