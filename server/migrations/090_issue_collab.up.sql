SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

-- Live issue descriptions. The combined revision keeps its meaning for
-- installed clients; the two counters let a title save and a description save
-- check only their own field.
ALTER TABLE issues
    ADD COLUMN title_revision integer NOT NULL DEFAULT 1,
    ADD COLUMN description_revision integer NOT NULL DEFAULT 1;

-- revision is the description_revision the stored Yjs state reflects.
CREATE TABLE issue_collab_states (
    workspace_id uuid NOT NULL,
    issue_id uuid NOT NULL,
    epoch uuid NOT NULL DEFAULT gen_random_uuid(),
    revision integer NOT NULL DEFAULT 0,
    state bytea,
    PRIMARY KEY (workspace_id, issue_id)
);
