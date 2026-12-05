ALTER TABLE issues DROP COLUMN dependency_start_user_id;
DROP FUNCTION agent_visible_to(uuid, uuid, text, uuid, uuid);
DELETE FROM chat_pinned_agents p USING agents a
WHERE p.workspace_id = a.workspace_id AND p.agent_id = a.id AND a.visibility = 'members' AND p.user_id <> a.created_by;
UPDATE agents SET visibility = 'private' WHERE visibility = 'members';
DROP TABLE agent_shared_members;
ALTER TABLE agents DROP CONSTRAINT agents_visibility_check;
ALTER TABLE agents ADD CONSTRAINT agents_visibility_check CHECK (
    visibility IN ('workspace', 'private') AND (NOT is_chief_of_staff OR visibility = 'workspace')
);
