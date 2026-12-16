SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

LOCK TABLE docs IN ACCESS EXCLUSIVE MODE;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM docs
        WHERE visibility = 'private' OR purge_pending_at IS NOT NULL
    ) THEN
        RAISE EXCEPTION 'cannot roll back private docs while private or purge-pending documents exist';
    END IF;
END $$;

CREATE OR REPLACE VIEW doc_readers AS
SELECT d.workspace_id, d.id AS doc_id, m.user_id FROM docs d
JOIN members m ON m.workspace_id = d.workspace_id
LEFT JOIN projects p ON p.workspace_id = d.workspace_id AND p.id = d.project_id
WHERE (m.role <> 'guest' AND (d.project_id IS NULL OR p.visibility = 'workspace'
        OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
        OR (p.lead_type = 'member' AND p.lead_id = m.user_id)))
    OR (p.id IS NOT NULL AND EXISTS (SELECT 1 FROM project_members pm
        WHERE pm.workspace_id = d.workspace_id AND pm.project_id = d.project_id AND pm.user_id = m.user_id));

CREATE OR REPLACE FUNCTION doc_readable_by(ws uuid, document uuid, viewer uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN viewer = '00000000-0000-0000-0000-000000000000'::uuid THEN EXISTS (
        SELECT FROM docs d LEFT JOIN projects p ON p.workspace_id=d.workspace_id AND p.id=d.project_id
        WHERE d.workspace_id=ws AND d.id=document AND (d.project_id IS NULL OR p.visibility='workspace')
    ) ELSE EXISTS (SELECT FROM doc_readers dr WHERE dr.workspace_id=ws AND dr.doc_id=document AND dr.user_id=viewer) END
$$;

DROP INDEX IF EXISTS idx_docs_purge_pending;
DROP INDEX IF EXISTS idx_docs_private_creator;

ALTER TABLE docs
    DROP CONSTRAINT IF EXISTS docs_private_placement_check,
    DROP CONSTRAINT IF EXISTS docs_visibility_check,
    DROP COLUMN IF EXISTS scope_changed_revision,
    DROP COLUMN IF EXISTS purge_pending_at,
    DROP COLUMN IF EXISTS visibility;
