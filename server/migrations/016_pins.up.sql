CREATE TABLE pins (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    item_type text NOT NULL CHECK (item_type IN ('issue', 'project')),
    item_id uuid NOT NULL,
    position integer NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX pins_user_item_idx ON pins (workspace_id, user_id, item_type, item_id);
CREATE INDEX pins_target_idx ON pins (workspace_id, item_type, item_id);
