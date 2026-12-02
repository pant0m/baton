SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

UPDATE doc_revisions r SET deliverable_pinned = true
FROM (
    SELECT workspace_id, doc_id, doc_revision FROM issue_deliverable_versions WHERE doc_id IS NOT NULL
    UNION
    SELECT workspace_id, current_doc_id, current_doc_revision FROM issue_deliverables WHERE current_doc_id IS NOT NULL
) pins
WHERE r.workspace_id = pins.workspace_id AND r.doc_id = pins.doc_id AND r.revision = pins.doc_revision;

CREATE INDEX pending_doc_history_idx ON doc_revisions(workspace_id,doc_id,revision) WHERE block_authors IS NULL;
