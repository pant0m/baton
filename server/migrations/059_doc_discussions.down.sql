DROP VIEW doc_readers;
DROP INDEX chats_doc_thread_idx;
ALTER TABLE chats DROP COLUMN doc_thread_id, DROP COLUMN doc_id;
