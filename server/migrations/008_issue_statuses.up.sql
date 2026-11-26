CREATE TABLE issue_statuses (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    key text NOT NULL,
    name text NOT NULL,
    category text NOT NULL CHECK (category IN ('unstarted', 'started', 'done', 'closed')),
    color text NOT NULL CHECK (color ~ '^#[0-9A-Fa-f]{6}$'),
    position int NOT NULL,
    is_builtin boolean NOT NULL,
    archived_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT issue_statuses_workspace_key UNIQUE (workspace_id, key)
);

CREATE UNIQUE INDEX issue_statuses_workspace_active_name
    ON issue_statuses (workspace_id, lower(name))
    WHERE archived_at IS NULL;

-- Keep the backfill catalogue in sync with service/status.go.
INSERT INTO issue_statuses (workspace_id, key, name, category, color, position, is_builtin, created_at, updated_at)
SELECT w.id, builtin.key, builtin.name, builtin.category, builtin.color, builtin.position, true, w.created_at, w.created_at
FROM workspaces w
CROSS JOIN (VALUES
    ('backlog',     'Backlog',     'unstarted', '#64748B', 0),
    ('todo',        'Todo',        'unstarted', '#64748B', 1),
    ('in_progress', 'In Progress', 'started',   '#2563EB', 0),
    ('in_review',   'In Review',   'started',   '#2563EB', 1),
    ('blocked',     'Blocked',     'started',   '#2563EB', 2),
    ('done',        'Done',        'done',      '#15803D', 0),
    ('cancelled',   'Cancelled',   'closed',    '#B91C1C', 0)
) AS builtin(key, name, category, color, position);
