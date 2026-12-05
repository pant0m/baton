-- Runtimes registered before sharing existed stay usable by the whole workspace.
-- custom_machine_name overrides the daemon-reported machine_name for display, so a
-- rename survives the next registration and the reported name stays known.
ALTER TABLE runtimes
    ADD COLUMN sharing_mode text NOT NULL DEFAULT 'workspace'
        CHECK (sharing_mode IN ('private', 'members', 'workspace')),
    ADD COLUMN custom_machine_name text NOT NULL DEFAULT '';

CREATE TABLE runtime_shared_members (
    workspace_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    user_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (runtime_id, user_id)
);

CREATE INDEX runtime_shared_members_workspace_user ON runtime_shared_members (workspace_id, user_id);
