CREATE TABLE chat_pinned_agents (
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    position integer NOT NULL CHECK (position >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id, agent_id)
);

CREATE INDEX chat_pinned_agents_user_order_idx
    ON chat_pinned_agents (workspace_id, user_id, position, created_at, agent_id);

CREATE INDEX chat_pinned_agents_agent_idx
    ON chat_pinned_agents (workspace_id, agent_id);
