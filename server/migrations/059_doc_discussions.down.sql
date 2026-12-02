SET LOCAL lock_timeout = '3s';
SET LOCAL statement_timeout = '30s';

DROP FUNCTION doc_readable_by(uuid, uuid, uuid);
DROP VIEW doc_readers;
DROP INDEX chats_doc_thread_idx;

-- Include detached threads, whose doc_id is retained after their root is deleted.
CREATE TEMP TABLE carrier_chats ON COMMIT DROP AS
SELECT workspace_id, id FROM chats WHERE doc_id IS NOT NULL OR doc_thread_id IS NOT NULL;
CREATE TEMP TABLE carrier_runs ON COMMIT DROP AS
SELECT r.workspace_id, r.id FROM runs r JOIN carrier_chats c ON c.workspace_id=r.workspace_id AND c.id=r.chat_id;
DELETE FROM run_inputs x USING carrier_runs r WHERE x.workspace_id=r.workspace_id AND x.run_id=r.id;
DELETE FROM run_events x USING carrier_runs r WHERE x.workspace_id=r.workspace_id AND x.run_id=r.id;
DELETE FROM run_usage x USING carrier_runs r WHERE x.workspace_id=r.workspace_id AND x.run_id=r.id;
UPDATE doc_comments d SET chat_id=NULL, run_id=NULL FROM carrier_chats c WHERE d.workspace_id=c.workspace_id AND d.chat_id=c.id;
DELETE FROM run_tokens x USING carrier_chats c WHERE x.workspace_id=c.workspace_id AND x.chat_id=c.id;
DELETE FROM runs x USING carrier_chats c WHERE x.workspace_id=c.workspace_id AND x.chat_id=c.id;
DELETE FROM chat_messages x USING carrier_chats c WHERE x.workspace_id=c.workspace_id AND x.chat_id=c.id;
DELETE FROM agent_chat_sessions x USING carrier_chats c WHERE x.workspace_id=c.workspace_id AND x.chat_id=c.id;
DELETE FROM issue_summons x USING carrier_chats c WHERE x.workspace_id=c.workspace_id AND x.chat_id=c.id;
DELETE FROM wakeups x USING carrier_chats c WHERE x.workspace_id=c.workspace_id AND x.chat_id=c.id;
DELETE FROM chats x USING carrier_chats c WHERE x.workspace_id=c.workspace_id AND x.id=c.id;
