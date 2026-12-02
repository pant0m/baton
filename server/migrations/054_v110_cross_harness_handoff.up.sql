-- Phase 1: Strict per-chat run serialization and multi-agent chat session watermarks.
DROP INDEX IF EXISTS runs_active_chat_session_unique;
CREATE UNIQUE INDEX runs_active_chat_unique ON runs (workspace_id, chat_id)
    WHERE chat_id IS NOT NULL AND status IN ('claimed', 'running');

ALTER TABLE agent_chat_sessions
    DROP CONSTRAINT agent_chat_sessions_pkey,
    ADD COLUMN synced_turn_seq bigint NOT NULL DEFAULT 0,
    ADD PRIMARY KEY (chat_id, agent_id);

UPDATE agent_chat_sessions s
SET synced_turn_seq = COALESCE((
    SELECT max(r.chat_turn_seq)
    FROM runs r
    WHERE r.workspace_id = s.workspace_id
      AND r.chat_id = s.chat_id
      AND r.agent_id = s.agent_id
      AND r.status = 'completed'
), 0);

-- Phase 1B: Monotonic commit-ordered issue activity watermark and delta session state.
ALTER TABLE issues
    ADD COLUMN activity_seq bigint NOT NULL DEFAULT 0;

ALTER TABLE comments
    ADD COLUMN issue_seq bigint NOT NULL DEFAULT 0;

WITH numbered AS (
    SELECT id, issue_id, row_number() OVER (PARTITION BY issue_id ORDER BY created_at ASC, id ASC) AS seq
    FROM comments
)
UPDATE comments c
SET issue_seq = numbered.seq
FROM numbered
WHERE c.id = numbered.id;

UPDATE issues i
SET activity_seq = COALESCE((
    SELECT max(c.issue_seq)
    FROM comments c
    WHERE c.issue_id = i.id
), 0);

CREATE INDEX comments_issue_seq_idx ON comments (workspace_id, issue_id, issue_seq ASC);

ALTER TABLE runs
    ADD COLUMN context_seq bigint NOT NULL DEFAULT 0,
    ADD COLUMN continuation_summary text NOT NULL DEFAULT '',
    ADD COLUMN continuation_fresh_session boolean NOT NULL DEFAULT false,
    ADD COLUMN continuation_hop smallint NOT NULL DEFAULT 0;

ALTER TABLE agent_issue_sessions
    ADD COLUMN synced_issue_seq bigint NOT NULL DEFAULT 0,
    ADD COLUMN synced_status_key text NOT NULL DEFAULT '',
    ADD COLUMN synced_description_sha text NOT NULL DEFAULT '';

-- Phase 2 & 3: Extend run trigger kinds and run_input kinds for peer ask/reply and checkpoint continuations.
ALTER TABLE runs
    DROP CONSTRAINT IF EXISTS runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'squad_parallel', 'squad_synthesis', 'squad_review',
        'ci_fix', 'chat', 'retry', 'restart', 'followup', 'dependency',
        'children_completed', 'failover', 'wakeup',
        'peer_ask', 'peer_reply', 'checkpoint_continue'
    ));

ALTER TABLE run_inputs
    DROP CONSTRAINT IF EXISTS run_inputs_kind_check,
    ADD CONSTRAINT run_inputs_kind_check CHECK (kind IN (
        'initial_comment', 'coalesced_comment', 'followup_comment',
        'restart_comment', 'steer_comment', 'steer_chat',
        'peer_ask', 'peer_reply'
    ));

-- Phase 2: Cooperative peer ask/reply mailbox table (lock order rank 15, after run_inputs).
CREATE TABLE peer_asks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    asker_agent_id uuid NOT NULL,
    asker_run_id uuid NOT NULL,
    target_agent_id uuid NOT NULL,
    ask_comment_id uuid NOT NULL,
    parent_ask_id uuid,
    depth smallint NOT NULL DEFAULT 0 CHECK (depth BETWEEN 0 AND 2),
    client_op_id text,
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'answered', 'failed', 'expired', 'cancelled')),
    resolution text NOT NULL DEFAULT ''
        CHECK (resolution IN (
            '', 'agent_reply', 'human_reply', 'auto_final_text', 'no_answer',
            'target_run_failed', 'target_archived', 'asker_archived',
            'cancelled_by_member', 'ask_deleted', 'expired'
        )),
    target_run_id uuid,
    reply_comment_id uuid,
    auto_reply_body text NOT NULL DEFAULT '',
    resume_state text NOT NULL DEFAULT 'none'
        CHECK (resume_state IN ('none', 'pending', 'enqueued', 'skipped')),
    resume_run_id uuid,
    expires_at timestamptz NOT NULL,
    resolved_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT peer_asks_not_self CHECK (asker_agent_id <> target_agent_id),
    CONSTRAINT peer_asks_resolved CHECK ((status = 'pending') = (resolved_at IS NULL)),
    CONSTRAINT peer_asks_pending_resume CHECK (status <> 'pending' OR resume_state = 'none')
);

CREATE UNIQUE INDEX peer_asks_one_pending_pair ON peer_asks (workspace_id, issue_id, asker_agent_id, target_agent_id)
    WHERE status = 'pending';
CREATE UNIQUE INDEX peer_asks_comment_unique ON peer_asks (ask_comment_id);
CREATE UNIQUE INDEX peer_asks_op_unique ON peer_asks (asker_run_id, client_op_id)
    WHERE client_op_id IS NOT NULL;
CREATE INDEX peer_asks_issue_idx ON peer_asks (workspace_id, issue_id, created_at DESC, id DESC);
CREATE INDEX peer_asks_target_run_idx ON peer_asks (workspace_id, target_run_id)
    WHERE status = 'pending' AND target_run_id IS NOT NULL;
CREATE INDEX peer_asks_expiry_idx ON peer_asks (expires_at)
    WHERE status = 'pending';
CREATE INDEX peer_asks_wake_idx ON peer_asks (workspace_id, issue_id)
    WHERE resume_state = 'pending';
