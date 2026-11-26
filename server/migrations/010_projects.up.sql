CREATE TABLE projects (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    icon text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'planned' CHECK (status IN ('planned', 'in_progress', 'paused', 'completed', 'cancelled')),
    priority text NOT NULL DEFAULT 'none' CHECK (priority IN ('urgent', 'high', 'medium', 'low', 'none')),
    lead_type text,
    lead_id uuid,
    start_date date,
    target_date date,
    workflow_id uuid,
    creator_type text NOT NULL,
    creator_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CHECK ((lead_type IS NULL) = (lead_id IS NULL)),
    CHECK (target_date >= start_date)
);

CREATE INDEX projects_workspace_created ON projects (workspace_id, created_at DESC, id);
CREATE INDEX projects_workspace_workflow ON projects (workspace_id, workflow_id) WHERE workflow_id IS NOT NULL;

CREATE TABLE project_resources (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('repository', 'local_directory')),
    ref jsonb NOT NULL,
    label text NOT NULL DEFAULT '',
    position integer NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX project_resources_position ON project_resources (workspace_id, project_id, position, id);

CREATE UNIQUE INDEX project_resources_repository_url ON project_resources (
    workspace_id, project_id, (regexp_replace(rtrim(ref->>'url', '/'), '[.]git$', '') COLLATE "C")
) WHERE kind = 'repository';

CREATE UNIQUE INDEX project_resources_machine ON project_resources (
    workspace_id, project_id, ((ref->>'machine_id') COLLATE "C")
) WHERE kind = 'local_directory';
