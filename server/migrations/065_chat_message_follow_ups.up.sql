ALTER TABLE chat_messages ADD COLUMN follow_ups text[] NOT NULL DEFAULT '{}';
