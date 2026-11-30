-- 041_team_mode_and_ux_v4.up.sql
-- Adds workspace invites (multi-user Team Mode), scoped short-lived daemon setup tokens
-- (AI-assisted onboarding), and shared-topic visibility + autopilot mode on chats.

CREATE TABLE workspace_invites (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    email text NOT NULL DEFAULT '',
    role text NOT NULL CHECK (role IN ('admin', 'member')),
    token_hash text NOT NULL UNIQUE,
    token_prefix text NOT NULL,
    invited_by uuid NOT NULL,
    expires_at timestamptz NOT NULL,
    accepted_by uuid,
    accepted_at timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX workspace_invites_ws_created_idx
    ON workspace_invites (workspace_id, created_at DESC, id DESC);

CREATE INDEX workspace_invites_pending_email_idx
    ON workspace_invites (lower(email))
    WHERE email <> '' AND accepted_at IS NULL AND revoked_at IS NULL;

CREATE TABLE daemon_setup_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    user_id uuid NOT NULL,
    token_hash text NOT NULL UNIQUE,
    token_prefix text NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX daemon_setup_tokens_ws_user_idx
    ON daemon_setup_tokens (workspace_id, user_id, created_at DESC);

ALTER TABLE chats
    ADD COLUMN visibility text NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'workspace')),
    ADD COLUMN auto_mode boolean NOT NULL DEFAULT false;

CREATE INDEX chats_workspace_shared_idx
    ON chats (workspace_id, visibility, archived_at, updated_at DESC, id DESC);
