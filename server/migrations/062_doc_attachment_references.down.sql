SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

DROP FUNCTION attachment_has_saved_reference(uuid, uuid);
DROP TABLE doc_attachment_grants;
ALTER TABLE attachments DROP COLUMN used_in_document;
DROP INDEX docs_attachment_refs_idx;
DROP INDEX doc_revisions_attachment_refs_idx;
DROP FUNCTION doc_attachment_ids(text);
