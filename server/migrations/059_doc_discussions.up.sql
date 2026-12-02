SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

WITH RECURSIVE threads AS (
 SELECT workspace_id,doc_id,id,id AS root FROM doc_comments WHERE parent_id IS NULL
 UNION ALL SELECT c.workspace_id,c.doc_id,c.id,t.root FROM doc_comments c JOIN threads t
 ON c.workspace_id=t.workspace_id AND c.doc_id=t.doc_id AND c.parent_id=t.id
)
UPDATE doc_comments c SET parent_id=t.root FROM threads t
WHERE c.workspace_id=t.workspace_id AND c.id=t.id AND c.parent_id IS NOT NULL AND c.parent_id<>t.root;
UPDATE chats c SET doc_id=d.doc_id,doc_thread_id=coalesce(d.parent_id,d.id),visibility='private'
FROM doc_comments d WHERE d.workspace_id=c.workspace_id AND d.chat_id=c.id;
CREATE INDEX chats_doc_thread_idx ON chats (workspace_id,doc_thread_id,agent_id) WHERE doc_thread_id IS NOT NULL;
CREATE VIEW doc_readers AS
SELECT d.workspace_id,d.id AS doc_id,m.user_id FROM docs d
JOIN members m ON m.workspace_id=d.workspace_id
LEFT JOIN projects p ON p.workspace_id=d.workspace_id AND p.id=d.project_id
WHERE d.project_id IS NULL OR p.visibility='workspace' OR (p.creator_type='member' AND p.creator_id=m.user_id)
 OR (p.lead_type='member' AND p.lead_id=m.user_id) OR EXISTS (
 SELECT 1 FROM project_members pm WHERE pm.workspace_id=d.workspace_id AND pm.project_id=d.project_id AND pm.user_id=m.user_id);

-- A run without a triggering member has only the workspace-visible audience.
CREATE FUNCTION doc_readable_by(ws uuid, document uuid, viewer uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN viewer = '00000000-0000-0000-0000-000000000000'::uuid THEN EXISTS (
        SELECT FROM docs d LEFT JOIN projects p ON p.workspace_id=d.workspace_id AND p.id=d.project_id
        WHERE d.workspace_id=ws AND d.id=document AND (d.project_id IS NULL OR p.visibility='workspace')
    ) ELSE EXISTS (SELECT FROM doc_readers dr WHERE dr.workspace_id=ws AND dr.doc_id=document AND dr.user_id=viewer) END
$$;
