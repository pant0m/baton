CREATE TABLE issue_properties (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 32),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
    kind text NOT NULL CHECK (kind IN (
        'text', 'number', 'select', 'multi_select', 'date', 'checkbox', 'url', 'actor', 'multi_actor'
    )),
    options jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(options) = 'array' AND jsonb_array_length(options) <= 200),
    position integer NOT NULL DEFAULT 0,
    archived_at timestamptz,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Archived definitions keep their name so old values stay readable; only active names must be unique.
CREATE UNIQUE INDEX issue_properties_workspace_active_name_key
    ON issue_properties (workspace_id, lower(name)) WHERE archived_at IS NULL;
CREATE INDEX issue_properties_workspace_position_idx ON issue_properties (workspace_id, position, id);

ALTER TABLE issues ADD COLUMN property_values jsonb NOT NULL DEFAULT '{}'::jsonb
    CHECK (jsonb_typeof(property_values) = 'object');
