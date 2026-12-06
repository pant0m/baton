DELETE FROM inbox_items WHERE kind = 'message_issue_draft';
DROP TABLE message_issue_drafts;
DROP TABLE im_binding_codes;
DROP TABLE im_sender_bindings;
DELETE FROM im_thread_sessions s WHERE NOT EXISTS (
    SELECT 1 FROM agent_messaging_channels c
    WHERE c.workspace_id = s.workspace_id AND c.id = s.channel_id AND c.owner_user_id = s.user_id
);
ALTER TABLE im_thread_sessions DROP COLUMN user_id, ADD UNIQUE (channel_id, external_thread_key);
ALTER TABLE im_inbound_dedup DROP COLUMN workspace_id, ADD PRIMARY KEY (channel_id, event_key);
