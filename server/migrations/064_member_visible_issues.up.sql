CREATE VIEW member_visible_issues AS
SELECT i.workspace_id, i.id AS issue_id, m.user_id
FROM issues i
JOIN members m ON m.workspace_id = i.workspace_id
LEFT JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
WHERE p.id IS NULL OR m.role = 'owner' OR p.visibility = 'workspace'
    OR (p.creator_type = 'member' AND p.creator_id = m.user_id)
    OR (p.lead_type = 'member' AND p.lead_id = m.user_id)
    OR EXISTS (SELECT 1 FROM project_members pm
               WHERE pm.workspace_id = i.workspace_id AND pm.project_id = i.project_id AND pm.user_id = m.user_id);

CREATE VIEW visible_inbox_items AS
SELECT i.* FROM inbox_items i
WHERE (i.issue_id IS NULL OR EXISTS (
    SELECT 1 FROM member_visible_issues v
    WHERE v.workspace_id = i.workspace_id AND v.issue_id = i.issue_id AND v.user_id = i.user_id
))
AND (i.kind <> 'review_requested' OR EXISTS (
    SELECT 1 FROM issue_reviews r
    WHERE r.workspace_id = i.workspace_id AND r.issue_id = i.issue_id
        AND r.reviewer_id = i.user_id AND r.id::text = i.details->>'review_id'
));

CREATE INDEX inbox_items_ws_user_issue_kind_idx
    ON inbox_items (workspace_id, user_id, issue_id, kind) WHERE issue_id IS NOT NULL;
