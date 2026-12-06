ALTER TABLE im_thread_sessions ADD COLUMN user_id uuid;
UPDATE im_thread_sessions s SET user_id = c.owner_user_id
FROM chats c WHERE c.workspace_id = s.workspace_id AND c.id = s.chat_id;
DELETE FROM im_thread_sessions WHERE user_id IS NULL;
ALTER TABLE im_thread_sessions ALTER COLUMN user_id SET NOT NULL,
    DROP CONSTRAINT im_thread_sessions_channel_id_external_thread_key_key,
    ADD UNIQUE (workspace_id, channel_id, external_thread_key, user_id);

ALTER TABLE im_inbound_dedup ADD COLUMN workspace_id uuid;
UPDATE im_inbound_dedup d SET workspace_id = c.workspace_id
FROM agent_messaging_channels c WHERE c.id = d.channel_id;
DELETE FROM im_inbound_dedup WHERE workspace_id IS NULL;
ALTER TABLE im_inbound_dedup ALTER COLUMN workspace_id SET NOT NULL,
    DROP CONSTRAINT im_inbound_dedup_pkey, ADD PRIMARY KEY (workspace_id, channel_id, event_key);

CREATE TABLE im_sender_bindings (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    channel_id uuid NOT NULL,
    sender_id text NOT NULL,
    user_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (workspace_id, channel_id, sender_id)
);
CREATE INDEX im_sender_bindings_member ON im_sender_bindings (workspace_id, user_id);

CREATE TABLE im_binding_codes (
    workspace_id uuid NOT NULL,
    channel_id uuid NOT NULL,
    sender_id text NOT NULL,
    token_hash bytea NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (workspace_id, channel_id, sender_id),
    UNIQUE (workspace_id, token_hash)
);

CREATE INDEX im_binding_codes_expiration ON im_binding_codes (workspace_id, expires_at);

CREATE TABLE message_issue_drafts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    channel_id uuid NOT NULL,
    provider text NOT NULL,
    external_thread_key text NOT NULL,
    reply_context_enc text NOT NULL DEFAULT '',
    title text NOT NULL,
    description text NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','created','discarded','expired')),
    issue_id uuid,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    CHECK ((status = 'created') = (issue_id IS NOT NULL))
);
CREATE INDEX message_issue_drafts_member ON message_issue_drafts (workspace_id, user_id);
