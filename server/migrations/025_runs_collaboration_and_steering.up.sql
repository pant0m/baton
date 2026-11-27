ALTER TABLE runs
    ALTER COLUMN issue_id DROP NOT NULL,
    ADD COLUMN chat_id uuid,
    ADD COLUMN chat_turn_seq bigint,
    ADD COLUMN squad_id uuid,
    ADD COLUMN is_guest boolean NOT NULL DEFAULT false,
    ADD COLUMN workflow_step text NOT NULL DEFAULT '',
    ADD COLUMN trigger_context jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN run_mode text NOT NULL DEFAULT 'json' CHECK (run_mode IN ('json', 'rpc')),
    ADD COLUMN steerable boolean NOT NULL DEFAULT false,
    DROP CONSTRAINT runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN (
        'assign', 'workflow', 'mention', 'reply', 'squad_dispatch', 'squad_handoff',
        'squad_escalation', 'chat', 'retry', 'restart', 'followup'
    )),
    ADD CONSTRAINT runs_issue_chat_check CHECK (
        (issue_id IS NOT NULL AND chat_id IS NULL AND chat_turn_seq IS NULL) OR (issue_id IS NULL AND chat_id IS NOT NULL AND chat_turn_seq IS NOT NULL)
    );

DROP INDEX runs_active_session_unique;
CREATE UNIQUE INDEX runs_active_issue_session_unique ON runs (workspace_id, agent_id, issue_id)
    WHERE issue_id IS NOT NULL AND status IN ('claimed', 'running');
CREATE UNIQUE INDEX runs_active_chat_session_unique ON runs (workspace_id, agent_id, chat_id)
    WHERE chat_id IS NOT NULL AND status IN ('claimed', 'running');
CREATE INDEX runs_chat_idx ON runs (workspace_id, chat_id, created_at DESC, id DESC)
    WHERE chat_id IS NOT NULL;
CREATE INDEX runs_chat_queue_idx ON runs (workspace_id, chat_id, chat_turn_seq ASC, created_at ASC, id ASC)
    WHERE chat_id IS NOT NULL AND status = 'queued';
CREATE INDEX runs_squad_queued_idx ON runs (workspace_id, squad_id) WHERE squad_id IS NOT NULL AND status = 'queued';

ALTER TABLE run_tokens
    ALTER COLUMN issue_id DROP NOT NULL,
    ADD COLUMN chat_id uuid,
    ADD COLUMN scope text NOT NULL DEFAULT 'issue' CHECK (scope IN ('issue', 'chat')),
    ADD CONSTRAINT run_tokens_scope_binding_check CHECK (
        (scope = 'issue' AND issue_id IS NOT NULL AND chat_id IS NULL)
        OR (scope = 'chat' AND issue_id IS NULL AND chat_id IS NOT NULL)
    );

CREATE TABLE run_inputs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    run_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN (
        'initial_comment', 'coalesced_comment', 'followup_comment', 'restart_comment', 'steer_comment', 'steer_chat'
    )),
    source_comment_id uuid,
    source_chat_message_id uuid,
    source_run_id uuid,
    root_id uuid,
    squad_id uuid,
    squad_role text NOT NULL DEFAULT '' CHECK (squad_role IN ('', 'leader', 'member')),
    is_guest boolean NOT NULL DEFAULT false,
    author_type text NOT NULL,
    author_id uuid NOT NULL,
    body text NOT NULL,
    status text NOT NULL CHECK (status IN ('pending', 'delivered', 'failed', 'uncertain', 'fallback_queued', 'superseded')),
    failure_reason text NOT NULL DEFAULT '',
    fallback_run_id uuid,
    bundled_at timestamptz,
    delivered_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT run_inputs_source_check CHECK (
        (kind = 'steer_chat' AND source_chat_message_id IS NOT NULL AND source_comment_id IS NULL)
        OR (kind <> 'steer_chat' AND source_comment_id IS NOT NULL AND source_chat_message_id IS NULL)
    ),
    CONSTRAINT run_inputs_fallback_check CHECK (
        (status = 'fallback_queued' AND fallback_run_id IS NOT NULL)
        OR (status <> 'fallback_queued' AND fallback_run_id IS NULL)
    )
);
CREATE UNIQUE INDEX run_inputs_run_comment_unique ON run_inputs (run_id, source_comment_id) WHERE source_comment_id IS NOT NULL;
CREATE UNIQUE INDEX run_inputs_run_chat_msg_unique ON run_inputs (run_id, source_chat_message_id) WHERE source_chat_message_id IS NOT NULL;
CREATE UNIQUE INDEX run_inputs_fallback_run_unique ON run_inputs (fallback_run_id) WHERE fallback_run_id IS NOT NULL;
CREATE INDEX run_inputs_run_created_idx ON run_inputs (workspace_id, run_id, created_at ASC, id ASC);
