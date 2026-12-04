ALTER TABLE quick_actions
    ADD COLUMN IF NOT EXISTS visibility text NOT NULL DEFAULT 'workspace'
    CONSTRAINT quick_actions_visibility_check CHECK (visibility IN ('workspace', 'private'));

CREATE INDEX IF NOT EXISTS quick_actions_workspace_visibility_creator_idx
    ON quick_actions (workspace_id, visibility, created_by);

CREATE TABLE IF NOT EXISTS project_folders (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    position integer NOT NULL DEFAULT 0,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS project_folders_workspace_pos_idx
    ON project_folders (workspace_id, position ASC, created_at ASC, id ASC);

ALTER TABLE projects
    ADD COLUMN IF NOT EXISTS folder_id uuid;

CREATE INDEX IF NOT EXISTS projects_workspace_folder_idx
    ON projects (workspace_id, folder_id)
    WHERE folder_id IS NOT NULL;
