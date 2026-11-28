CREATE TABLE labels (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    color text NOT NULL,
    description text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX labels_workspace_lower_name_idx ON labels (workspace_id, lower(name));
CREATE INDEX labels_workspace_id_idx ON labels (workspace_id);

CREATE TABLE issue_labels (
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    label_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, issue_id, label_id)
);
CREATE INDEX issue_labels_label_idx ON issue_labels (workspace_id, label_id);
