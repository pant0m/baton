-- The ID token of an OIDC sign-in, kept only to sign the person out of the
-- provider; cleared when the session is revoked.
ALTER TABLE user_sessions ADD COLUMN oidc_id_token text;
