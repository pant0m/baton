DO $$
BEGIN
    LOCK TABLE runs, run_tokens IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM runs WHERE chat_id IS NOT NULL OR trigger_kind NOT IN ('assign', 'retry'))
        OR EXISTS (SELECT 1 FROM run_tokens WHERE chat_id IS NOT NULL)
    THEN
        RAISE EXCEPTION 'cannot revert migration 025 while chat runs, chat tokens, or non-legacy run triggers exist';
    END IF;
END $$;

DROP TABLE run_inputs;

ALTER TABLE run_tokens
    DROP CONSTRAINT run_tokens_scope_binding_check,
    DROP COLUMN scope,
    DROP COLUMN chat_id,
    ALTER COLUMN issue_id SET NOT NULL;

DROP INDEX runs_squad_queued_idx;
DROP INDEX runs_chat_queue_idx;
DROP INDEX runs_chat_idx;
DROP INDEX runs_active_chat_session_unique;
DROP INDEX runs_active_issue_session_unique;

ALTER TABLE runs
    DROP CONSTRAINT runs_issue_chat_check,
    DROP CONSTRAINT runs_trigger_kind_check,
    ADD CONSTRAINT runs_trigger_kind_check CHECK (trigger_kind IN ('assign', 'retry')),
    DROP COLUMN steerable,
    DROP COLUMN run_mode,
    DROP COLUMN trigger_context,
    DROP COLUMN workflow_step,
    DROP COLUMN is_guest,
    DROP COLUMN squad_id,
    DROP COLUMN chat_turn_seq,
    DROP COLUMN chat_id,
    ALTER COLUMN issue_id SET NOT NULL;

CREATE UNIQUE INDEX runs_active_session_unique ON runs (workspace_id, agent_id, issue_id)
    WHERE status IN ('claimed', 'running');
