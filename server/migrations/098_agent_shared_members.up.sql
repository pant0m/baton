ALTER TABLE agents DROP CONSTRAINT agents_visibility_check;
ALTER TABLE agents ADD CONSTRAINT agents_visibility_check CHECK (
    visibility IN ('workspace', 'members', 'private') AND (NOT is_chief_of_staff OR visibility = 'workspace')
);

CREATE TABLE agent_shared_members (
    workspace_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    user_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, user_id)
);
CREATE INDEX agent_shared_members_workspace_user ON agent_shared_members (workspace_id, user_id);

ALTER TABLE issues ADD COLUMN dependency_start_user_id uuid;

-- Membership and role are checked at read time so a grant follows workspace access.
CREATE FUNCTION agent_visible_to(ws uuid, agent uuid, visibility text, creator uuid, viewer uuid)
RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT visibility = 'workspace' OR (visibility = 'private' AND creator = viewer) OR (
        visibility = 'members' AND EXISTS (
            SELECT 1 FROM members m WHERE m.workspace_id = ws AND m.user_id = viewer
                AND m.role <> 'guest' AND (creator = viewer OR m.role IN ('owner', 'admin') OR EXISTS (
                    SELECT 1 FROM agent_shared_members sm
                    WHERE sm.workspace_id = ws AND sm.agent_id = agent AND sm.user_id = m.user_id
                ))
        )
    )
$$;
