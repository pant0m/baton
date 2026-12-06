SET LOCAL lock_timeout = '10s';
ALTER TABLE mcp_personal_connections ADD COLUMN refresh_failed boolean NOT NULL DEFAULT false;
ALTER TABLE mcp_oauth_states ADD COLUMN return_to text NOT NULL DEFAULT 'settings' CHECK (return_to IN ('settings','apps'));
-- Personal accounts can only be connected from the Apps page.
UPDATE mcp_oauth_states SET return_to='apps' WHERE account_scope='personal';
