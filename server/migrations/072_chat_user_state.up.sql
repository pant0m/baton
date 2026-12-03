CREATE TABLE chat_user_states (
    workspace_id uuid NOT NULL,
    chat_id uuid NOT NULL,
    user_id uuid NOT NULL,
    last_read_at timestamptz,
    last_read_turn_seq bigint,
    pinned_at timestamptz,
    PRIMARY KEY (workspace_id, chat_id, user_id),
    CHECK ((last_read_at IS NULL) = (last_read_turn_seq IS NULL))
);

CREATE INDEX chat_messages_unread_idx ON chat_messages (workspace_id, chat_id, created_at DESC, turn_seq DESC)
    WHERE role = 'assistant' AND status = 'committed' AND withdrawn_at IS NULL;
