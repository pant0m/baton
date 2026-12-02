DELETE FROM agent_chat_sessions old
USING agent_chat_sessions newer
WHERE old.chat_id = newer.chat_id
    AND old.agent_id = newer.agent_id
    AND (old.updated_at, old.runtime_id) < (newer.updated_at, newer.runtime_id);

ALTER TABLE agent_chat_sessions
    DROP CONSTRAINT agent_chat_sessions_pkey,
    ADD PRIMARY KEY (chat_id, agent_id);

DELETE FROM agent_issue_sessions old
USING agent_issue_sessions newer
WHERE old.agent_id = newer.agent_id
    AND old.issue_id = newer.issue_id
    AND (old.updated_at, old.runtime_id) < (newer.updated_at, newer.runtime_id);

ALTER TABLE agent_issue_sessions
    DROP CONSTRAINT agent_issue_sessions_pkey,
    ADD PRIMARY KEY (agent_id, issue_id);
