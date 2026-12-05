SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

-- The previous schema has no guest role. Remove guests instead of widening
-- their access to every workspace-visible project.
DELETE FROM project_members pm USING members m
WHERE m.role = 'guest' AND pm.workspace_id = m.workspace_id AND pm.user_id = m.user_id;
DELETE FROM project_subscribers s USING members m
WHERE m.role = 'guest' AND s.workspace_id = m.workspace_id AND s.user_id = m.user_id;
DELETE FROM members WHERE role = 'guest';
DELETE FROM workspace_invites WHERE role = 'guest';

CREATE OR REPLACE VIEW visible_inbox_items AS
SELECT i.* FROM inbox_items i
WHERE (i.issue_id IS NULL OR EXISTS (
    SELECT 1 FROM member_visible_issues v
    WHERE v.workspace_id = i.workspace_id AND v.issue_id = i.issue_id AND v.user_id = i.user_id
))
AND (i.kind <> 'review_requested' OR EXISTS (
    SELECT 1 FROM issue_reviews r
    WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.issue_id
        AND r.reviewer_id = i.user_id AND r.id::text = i.details->>'review_id'
))
AND (i.issue_id IS NOT NULL OR i.kind NOT IN ('project_status_changed', 'project_archived', 'project_restored') OR EXISTS (
    SELECT 1 FROM projects p
    JOIN members m ON m.workspace_id = p.workspace_id AND m.user_id = i.user_id
    WHERE p.workspace_id = i.workspace_id AND p.id::text = i.details->>'project_id'
        AND (m.role = 'owner' OR p.visibility = 'workspace'
            OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
            OR (p.lead_type = 'member' AND p.lead_id = m.user_id)
            OR EXISTS (SELECT 1 FROM project_members pm
                       WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = m.user_id))
));

CREATE OR REPLACE VIEW doc_readers AS
SELECT d.workspace_id,d.id AS doc_id,m.user_id FROM docs d
JOIN members m ON m.workspace_id=d.workspace_id
LEFT JOIN projects p ON p.workspace_id=d.workspace_id AND p.id=d.project_id
WHERE d.project_id IS NULL OR p.visibility='workspace' OR (p.creator_type='member' AND p.creator_id=m.user_id)
 OR (p.lead_type='member' AND p.lead_id=m.user_id) OR EXISTS (
 SELECT 1 FROM project_members pm WHERE pm.workspace_id=d.workspace_id AND pm.project_id=d.project_id AND pm.user_id=m.user_id);

CREATE OR REPLACE VIEW member_visible_issues AS
SELECT i.workspace_id, i.id AS issue_id, m.user_id
FROM issues i
JOIN members m ON m.workspace_id = i.workspace_id
LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
WHERE p.id IS NULL OR m.role = 'owner' OR p.visibility = 'workspace'
    OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
    OR (p.lead_type = 'member' AND p.lead_id = m.user_id)
    OR EXISTS (SELECT 1 FROM project_members pm
               WHERE pm.workspace_id = i.workspace_id AND pm.project_id = i.project_id AND pm.user_id = m.user_id);

ALTER TABLE workspace_invites DROP CONSTRAINT workspace_invites_project_ids_check;
ALTER TABLE workspace_invites DROP COLUMN project_ids;
ALTER TABLE workspace_invites DROP CONSTRAINT workspace_invites_role_check;
ALTER TABLE workspace_invites ADD CONSTRAINT workspace_invites_role_check
    CHECK (role IN ('admin', 'member'));

ALTER TABLE members DROP CONSTRAINT members_role_check;
