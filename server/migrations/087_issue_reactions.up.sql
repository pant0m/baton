CREATE TABLE issue_reactions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    actor_type text NOT NULL CHECK (actor_type IN ('member', 'agent')),
    actor_id uuid NOT NULL,
    emoji text NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT issue_reactions_workspace_issue_actor_emoji_key UNIQUE (workspace_id, issue_id, actor_type, actor_id, emoji)
);

CREATE INDEX issue_reactions_workspace_issue_idx ON issue_reactions (workspace_id, issue_id, created_at ASC, id ASC);
