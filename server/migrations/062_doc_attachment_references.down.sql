SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

DROP TRIGGER remember_revision_attachments ON doc_revisions;
DROP FUNCTION remember_document_attachments();
DROP FUNCTION attachment_has_saved_reference(uuid, uuid);
ALTER TABLE attachments DROP COLUMN used_in_document;
DROP INDEX docs_attachment_refs_idx;
DROP INDEX doc_revisions_attachment_refs_idx;
DROP FUNCTION doc_attachment_ids(text);
