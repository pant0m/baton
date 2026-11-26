CREATE TABLE workflows (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    is_default boolean NOT NULL DEFAULT false,
    created_by uuid,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    deleted_at timestamptz,
    CHECK (CASE WHEN is_default THEN name = 'Default' AND deleted_at IS NULL ELSE lower(name) <> 'default' END)
);

CREATE UNIQUE INDEX workflows_workspace_active_name
    ON workflows (workspace_id, lower(name)) WHERE deleted_at IS NULL;

CREATE TABLE workflow_steps (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    workflow_id uuid NOT NULL,
    status_key text NOT NULL,
    position int NOT NULL,
    handler_type text NOT NULL CHECK (handler_type IN ('none', 'member', 'agent', 'squad')),
    handler_id uuid,
    instructions text NOT NULL DEFAULT '',
    next_status_key text,
    back_status_key text,
    UNIQUE (workflow_id, status_key),
    CHECK ((handler_type = 'none') = (handler_id IS NULL))
);

CREATE INDEX workflow_steps_workspace_status ON workflow_steps (workspace_id, status_key);

INSERT INTO workflows (workspace_id, name, is_default, created_by, created_at, updated_at)
SELECT w.id, 'Default', true, (
    SELECT m.user_id FROM members m
    WHERE m.workspace_id = w.id AND m.role = 'owner'
    ORDER BY m.created_at, m.user_id LIMIT 1
), w.created_at, w.created_at
FROM workspaces w;

INSERT INTO workflow_steps (workspace_id, workflow_id, status_key, position, handler_type)
SELECT s.workspace_id, w.id, s.key, row_number() OVER (
    PARTITION BY s.workspace_id ORDER BY
        CASE s.category WHEN 'unstarted' THEN 1 WHEN 'started' THEN 2 WHEN 'done' THEN 3 WHEN 'closed' THEN 4 END,
        s.position, s.key
) - 1, 'none'
FROM issue_statuses s
JOIN workflows w ON w.workspace_id = s.workspace_id AND w.is_default
WHERE s.archived_at IS NULL;
