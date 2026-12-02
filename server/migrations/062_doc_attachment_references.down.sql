SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

DROP INDEX doc_revisions_attachment_refs_idx;
DROP FUNCTION doc_attachment_ids(text);
