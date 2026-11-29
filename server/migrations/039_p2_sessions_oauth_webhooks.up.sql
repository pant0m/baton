CREATE TABLE user_sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL,
    auth_method text NOT NULL CHECK (auth_method IN ('email', 'github', 'oidc')),
    user_agent text NOT NULL DEFAULT '',
    ip_address text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz
);

CREATE INDEX user_sessions_user_created_idx ON user_sessions (user_id, created_at DESC, id DESC);

CREATE TABLE oauth_identities (
    provider text NOT NULL CHECK (provider IN ('github', 'oidc')),
    subject text NOT NULL,
    user_id uuid NOT NULL,
    email text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (provider, subject)
);

CREATE INDEX oauth_identities_user_idx ON oauth_identities (user_id);

CREATE TABLE workspace_webhooks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    name text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('generic', 'slack', 'feishu', 'telegram')),
    target_url text NOT NULL DEFAULT '',
    secret text NOT NULL,
    events jsonb NOT NULL DEFAULT '[]'::jsonb,
    enabled boolean NOT NULL DEFAULT true,
    inbound_token_hash text NOT NULL UNIQUE,
    inbound_token_prefix text NOT NULL,
    last_delivery_status int,
    last_delivery_error text NOT NULL DEFAULT '',
    last_triggered_at timestamptz,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX workspace_webhooks_workspace_created_idx ON workspace_webhooks (workspace_id, created_at DESC, id DESC);
