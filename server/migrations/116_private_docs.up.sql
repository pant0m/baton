SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE docs
    ADD COLUMN visibility TEXT NOT NULL DEFAULT 'workspace',
    ADD COLUMN purge_pending_at TIMESTAMPTZ,
    ADD COLUMN scope_changed_revision INTEGER NOT NULL DEFAULT 0;

ALTER TABLE docs
    ADD CONSTRAINT docs_visibility_check
    CHECK (visibility IN ('workspace', 'private'));

ALTER TABLE docs
    ADD CONSTRAINT docs_private_placement_check
    CHECK (
        visibility = 'workspace'
        OR (
            created_by_type = 'member'
            AND project_id IS NULL
            AND folder_id IS NULL
            AND parent_id IS NULL
        )
    );

CREATE INDEX idx_docs_private_creator
    ON docs (workspace_id, created_by_id)
    WHERE visibility = 'private' AND purge_pending_at IS NULL;

CREATE INDEX idx_docs_purge_pending
    ON docs (purge_pending_at, id)
    WHERE purge_pending_at IS NOT NULL;

CREATE OR REPLACE VIEW doc_readers AS
SELECT d.workspace_id, d.id AS doc_id, m.user_id
FROM docs d
JOIN members m ON m.workspace_id = d.workspace_id
LEFT JOIN projects p ON p.workspace_id = d.workspace_id AND p.id = d.project_id
WHERE d.purge_pending_at IS NULL
  AND (
      (d.visibility = 'private'
          AND m.role <> 'guest'
          AND d.created_by_type = 'member'
          AND d.created_by_id = m.user_id)
      OR (d.visibility = 'workspace'
          AND ((m.role <> 'guest'
                  AND (d.project_id IS NULL
                      OR p.visibility = 'workspace'
                      OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
                      OR (p.lead_type = 'member' AND p.lead_id = m.user_id)))
              OR (p.id IS NOT NULL AND EXISTS (
                  SELECT 1 FROM project_members pm
                  WHERE pm.workspace_id = d.workspace_id
                    AND pm.project_id = d.project_id
                    AND pm.user_id = m.user_id
              ))))
  );

CREATE OR REPLACE FUNCTION doc_readable_by(ws uuid, document uuid, viewer uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN viewer = '00000000-0000-0000-0000-000000000000'::uuid THEN EXISTS (
        SELECT FROM docs d
        LEFT JOIN projects p ON p.workspace_id = d.workspace_id AND p.id = d.project_id
        WHERE d.workspace_id = ws
          AND d.id = document
          AND d.purge_pending_at IS NULL
          AND d.visibility = 'workspace'
          AND (d.project_id IS NULL OR p.visibility = 'workspace')
    ) ELSE EXISTS (
        SELECT FROM doc_readers dr
        WHERE dr.workspace_id = ws AND dr.doc_id = document AND dr.user_id = viewer
    ) END
$$;
