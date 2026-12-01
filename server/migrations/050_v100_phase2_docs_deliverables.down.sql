ALTER TABLE issue_reviews DROP COLUMN IF EXISTS frozen_deliverables;

DROP INDEX IF EXISTS issue_deliverable_versions_doc_idx;
DROP INDEX IF EXISTS issue_deliverable_versions_attachment_idx;
DROP INDEX IF EXISTS issue_deliverable_versions_issue_idx;
DROP TABLE IF EXISTS issue_deliverable_versions;

DROP INDEX IF EXISTS issue_deliverables_doc_idx;
DROP TABLE IF EXISTS issue_deliverables;

DROP INDEX IF EXISTS doc_comments_workspace_doc_created_idx;
DROP TABLE IF EXISTS doc_comments;

DROP TABLE IF EXISTS doc_revisions;

DROP INDEX IF EXISTS docs_workspace_updated_idx;
DROP INDEX IF EXISTS docs_workspace_parent_position_idx;
DROP TABLE IF EXISTS docs;
