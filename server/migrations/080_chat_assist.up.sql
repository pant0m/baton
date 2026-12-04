ALTER TABLE chats ADD COLUMN title_is_automatic boolean NOT NULL DEFAULT false;
ALTER TABLE chat_messages ADD COLUMN assist_follow_ups jsonb;
