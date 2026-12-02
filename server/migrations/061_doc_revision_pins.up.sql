ALTER TABLE doc_revisions ADD COLUMN deliverable_pinned boolean NOT NULL DEFAULT false;

UPDATE doc_revisions r SET deliverable_pinned = true
FROM (
    SELECT workspace_id, doc_id, doc_revision FROM issue_deliverable_versions WHERE doc_id IS NOT NULL
    UNION
    SELECT workspace_id, current_doc_id, current_doc_revision FROM issue_deliverables WHERE current_doc_id IS NOT NULL
) pins
WHERE r.workspace_id = pins.workspace_id AND r.doc_id = pins.doc_id AND r.revision = pins.doc_revision;
