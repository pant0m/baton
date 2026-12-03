CREATE TABLE doc_folders (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    parent_id uuid,
    name text NOT NULL,
    position float8 NOT NULL DEFAULT 0,
    created_by_type text NOT NULL,
    created_by_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    deleted_at timestamptz
);

CREATE INDEX doc_folders_workspace_parent_position_idx
    ON doc_folders (workspace_id, parent_id, position)
    WHERE deleted_at IS NULL;

ALTER TABLE docs ADD COLUMN folder_id uuid;

CREATE INDEX docs_workspace_folder_position_idx
    ON docs (workspace_id, folder_id, position);
