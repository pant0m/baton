CREATE TABLE issue_activities (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    actor_type text NOT NULL,
    actor_id uuid NOT NULL,
    action text NOT NULL,
    details jsonb NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE INDEX issue_activities_issue_timeline_idx ON issue_activities (issue_id, created_at, id);
