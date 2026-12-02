ALTER TABLE agent_chat_sessions
    DROP CONSTRAINT agent_chat_sessions_pkey,
    ADD PRIMARY KEY (chat_id, agent_id, runtime_id);

ALTER TABLE agent_issue_sessions
    DROP CONSTRAINT agent_issue_sessions_pkey,
    ADD PRIMARY KEY (agent_id, issue_id, runtime_id);
