CREATE TABLE issue_views (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    owner_id uuid NOT NULL,
    name text NOT NULL,
    -- NULL scopes the view to the workspace issues page, otherwise to one project page.
    project_id uuid,
    layout text NOT NULL CHECK (layout IN ('board', 'list')),
    filters jsonb NOT NULL,
    shared boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX issue_views_owner_scope_name_idx ON issue_views (
    workspace_id, owner_id, COALESCE(project_id, '00000000-0000-0000-0000-000000000000'::uuid), lower(name)
);
CREATE INDEX issue_views_scope_idx ON issue_views (workspace_id, project_id);
