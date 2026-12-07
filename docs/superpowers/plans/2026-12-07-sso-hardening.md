# Single Sign-On Hardening Implementation Plan

**Goal** — Make OIDC sign-in fit a team that runs its own identity provider: a person who leaves loses access, a failed sign-in explains itself on the sign-in page, the code exchange uses PKCE, signing out of Baton also signs out of the provider, an administrator can turn off email-code sign-in, and sign-in failures are logged.

**Architecture** — Revocation stays account-level: removing a member (or leaving) locks the account's `users` row before the member rows, and when no active workspace membership is left, revokes every `user_sessions` and `access_tokens` row in the same transaction. A new `POST /api/members/{user_id}/sign-out` lets an owner or administrator of every workspace the target belongs to revoke them on demand. OAuth failures are classified into a fixed set of codes in the service and redirected to `/login?error=<code>`. The PKCE verifier is derived server-side from the state nonce with the server secret, so it never travels in a URL. The OIDC ID token is kept in `user_sessions.oidc_id_token` (migration 112), cleared on every revocation, and used only to build the provider's end-session URL at sign-out. `BATON_EMAIL_CODE_LOGIN=false` turns off `send-code` and `verify-code`.

### Task 1 — Revocation when membership ends, and "sign out everywhere"

- Write failing service tests: removal of a member who has no other workspace revokes sessions, tokens and unused setup tokens; removal of a member who still belongs to another workspace keeps them; leaving behaves the same.
- Write failing handler tests for `POST /api/members/{user_id}/sign-out`: owner and administrator succeed; refused for self, for a member, for an administrator acting on an owner, and when the target belongs to a workspace the actor does not administer; realtime sockets close.
- Add the queries, `WorkspaceService.SignOutMember`, the route, a daemon hub `DisconnectUser`, and update `docs/architecture/lock-order.md`.

### Task 2 — Failed sign-in lands on the sign-in page, PKCE, server logs

- Write failing handler tests against a fake provider: each failure (cancelled, state, unverified email, sign-up refused, wrong client secret, provider down) redirects to `/login?error=<code>` with a safe `next`, never with upstream text; the authorize URL carries an S256 challenge and the token request the matching verifier; failures are logged with provider, code and upstream status and without code, token, secret or state.
- Add `service.OAuthError` classification, the redirect in `startOAuth` and `callbackOAuth`, and the PKCE helpers in `internal/auth`.
- Show the localized error on the sign-in page (zh-CN and en) with the provider buttons as the retry.

### Task 3 — Provider sign-out

- Migration 112 adds `user_sessions.oidc_id_token`; migration test located by name suffix.
- Write failing tests: an OIDC session whose provider advertises `end_session_endpoint` gets `end_session_url` with `id_token_hint`, `client_id` and `post_logout_redirect_uri`; other sessions get 204; every revocation clears the stored token; no API returns it.
- `logout()` in `packages/core` returns the URL (zod, optional); the web client follows it, the desktop client ignores it.

### Task 4 — Turning off email-code sign-in

- Config `BATON_EMAIL_CODE_LOGIN` (default true), refused at start without GitHub or OIDC configured.
- `send-code` and `verify-code` answer 403 `email_code_disabled`; account deletion codes keep working.
- The sign-in page shows only provider buttons; the desktop app, which cannot use SSO yet, says to use a browser instead.

### Task 5 — Documentation and verification

- Administrator guide `docs/guides/sso-keycloak.md` and `docs/guides/sso-keycloak.zh-CN.md`, linked from both READMEs; update `docs/architecture/design.md`, `deploy/.env.prod.example`.
- e2e: failed sign-in page, signing a member out everywhere.
- Run Go tests (`-race`) for `service`, `handler`, `config`, `auth`, `daemonws`, `migrations`; vitest for `core`, `views`; typecheck, lint, lint rules; the touched e2e specs.
