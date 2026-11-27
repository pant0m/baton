DO $$
BEGIN
    LOCK TABLE chats, chat_messages, agent_chat_sessions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM chats)
        OR EXISTS (SELECT 1 FROM chat_messages)
        OR EXISTS (SELECT 1 FROM agent_chat_sessions)
    THEN
        RAISE EXCEPTION 'cannot revert migration 024 while chat data exists';
    END IF;
END $$;

DROP TABLE agent_chat_sessions;
DROP TABLE chat_messages;
DROP TABLE chats;
