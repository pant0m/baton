ALTER TABLE plugins ADD COLUMN ui_json jsonb NOT NULL DEFAULT '{"version":1,"pages":[]}';

CREATE TABLE plugin_data (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    plugin_id uuid NOT NULL,
    project_id uuid,
    key text NOT NULL CHECK (char_length(key) BETWEEN 1 AND 64),
    value jsonb NOT NULL CHECK (jsonb_typeof(value) IN ('object', 'array')),
    size_bytes integer NOT NULL CHECK (size_bytes BETWEEN 1 AND 65536),
    UNIQUE NULLS NOT DISTINCT (workspace_id, plugin_id, project_id, key)
);

CREATE INDEX plugin_data_project_idx ON plugin_data (workspace_id, project_id, id) WHERE project_id IS NOT NULL;
