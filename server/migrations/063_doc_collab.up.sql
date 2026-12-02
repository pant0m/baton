CREATE TABLE doc_collab_states (
    workspace_id uuid NOT NULL,
    doc_id uuid NOT NULL,
    epoch uuid NOT NULL DEFAULT gen_random_uuid(),
    revision integer NOT NULL DEFAULT 0,
    state bytea,
    PRIMARY KEY (workspace_id, doc_id)
);
ALTER TABLE doc_revisions ADD COLUMN contributors jsonb;
