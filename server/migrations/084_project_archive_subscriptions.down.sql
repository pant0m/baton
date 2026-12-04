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
));

DROP TABLE project_activities;
DROP TABLE project_subscribers;

ALTER TABLE projects
DROP CONSTRAINT projects_archived_by_check,
DROP COLUMN archived_by,
DROP COLUMN archived_at;
