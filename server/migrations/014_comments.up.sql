CREATE TABLE comments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    root_id uuid,
    reply_to_id uuid,
    author_type text NOT NULL,
    author_id uuid NOT NULL,
    body text NOT NULL,
    is_note boolean NOT NULL DEFAULT false,
    mentions jsonb NOT NULL DEFAULT '[]'::jsonb,
    revision integer NOT NULL DEFAULT 1,
    deleted_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CHECK ((root_id IS NULL) = (reply_to_id IS NULL))
);

CREATE INDEX comments_issue_timeline_idx ON comments (issue_id, created_at, id);
CREATE INDEX comments_thread_replies_idx ON comments (workspace_id, issue_id, root_id) WHERE root_id IS NOT NULL;
