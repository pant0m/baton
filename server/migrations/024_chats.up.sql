CREATE TABLE chats (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    title text NOT NULL,
    next_turn_seq bigint NOT NULL DEFAULT 0,
    pending_draft_recovery jsonb,
    archived_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE INDEX chats_owner_idx ON chats (workspace_id, owner_user_id, archived_at, updated_at DESC, id DESC);

CREATE TABLE chat_messages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    chat_id uuid NOT NULL,
    turn_seq bigint NOT NULL,
    role text NOT NULL CHECK (role IN ('user', 'assistant')),
    author_type text NOT NULL CHECK (author_type IN ('member', 'agent')),
    author_id uuid NOT NULL,
    body text NOT NULL,
    run_id uuid,
    steered_run_id uuid,
    client_op_id text,
    withdrawn_at timestamptz,
    status text NOT NULL CHECK (status IN ('committed', 'cancelled', 'failed')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE INDEX chat_messages_chat_seq_idx ON chat_messages (workspace_id, chat_id, turn_seq ASC, created_at ASC, id ASC)
    WHERE withdrawn_at IS NULL;
CREATE UNIQUE INDEX chat_messages_assistant_run_unique ON chat_messages (workspace_id, run_id)
    WHERE role = 'assistant' AND run_id IS NOT NULL;
CREATE UNIQUE INDEX chat_messages_client_op_unique ON chat_messages (workspace_id, chat_id, author_id, client_op_id)
    WHERE client_op_id IS NOT NULL;

CREATE TABLE agent_chat_sessions (
    workspace_id uuid NOT NULL,
    chat_id uuid PRIMARY KEY,
    owner_user_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    session_id text NOT NULL,
    updated_at timestamptz NOT NULL
);
