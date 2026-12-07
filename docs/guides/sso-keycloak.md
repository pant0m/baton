# Single sign-on with OIDC (Keycloak example)

[简体中文](sso-keycloak.zh-CN.md)

This guide is for the administrator of a self-hosted Baton server who wants people to sign in through the company identity provider. Keycloak is the worked example; any OpenID Connect provider works the same way where the steps say so. The examples use `https://baton.example.com` for Baton (`BATON_APP_URL`) and `https://sso.example.com/realms/corp` for the Keycloak realm.

## How Baton uses the provider

- Baton uses the authorization code flow with PKCE (S256) and a confidential client. It asks for the scopes `openid email profile` and reads `sub`, `email`, `email_verified`, `name` and `preferred_username` from the provider's userinfo endpoint.
- **Accounts are matched by verified email.** The first sign-in links the provider account to the Baton account with the same email, or creates one when sign-up is allowed. Whoever can mark an email as verified in the provider can therefore sign in to the Baton account with that email.
- **Baton refuses an email the provider does not mark as verified** (`email_verified` missing or `false`).
- Changing someone's email in the provider later does not change it in Baton. Baton keeps signing them in to the same account through the provider's subject.
- Baton does not check back with the provider after sign-in. A Baton session lasts `BATON_AUTH_TOKEN_TTL` (30 days by default) even if the person is disabled in the provider, so offboarding also happens in Baton (see the checklist below).

## Keycloak client

The examples use a realm named `corp`; create one first if you have none (the realm list at the top left → **Create realm**). In the realm, create a client (**Clients → Create client**):

| Setting | Value |
| --- | --- |
| Client type | OpenID Connect |
| Client ID | `baton` (any value; it goes in `BATON_OIDC_CLIENT_ID`) |
| Client authentication | On |
| Authorization | Off |
| Authentication flow | **Standard flow** only. Turn off direct access grants, implicit flow, service accounts, device authorization and CIBA. |
| Require PKCE | Optional. When on, set **PKCE Method** to `S256` (under **Capability config** in Keycloak 26.8, on the **Advanced** tab in earlier versions). Baton always sends a challenge, so sign-in works either way. |
| Valid redirect URIs | `https://baton.example.com/api/auth/oauth/oidc/callback` |
| Valid post logout redirect URIs | `https://baton.example.com/login` |
| Web origins | Leave empty; the browser never calls Keycloak from Baton's pages. |

Copy the secret from the client's **Credentials** tab into `BATON_OIDC_CLIENT_SECRET`.

Both URIs are exact: same scheme, host, port and path as `BATON_APP_URL`, without a trailing slash. The post-logout URI is what lets **Sign out** in Baton end the Keycloak session too; without it Keycloak stops on an "Invalid redirect uri" error page after sign-out, with no link back to Baton; the Baton session has already ended by then.

### The hostname Keycloak advertises

Baton reads `https://sso.example.com/realms/corp/.well-known/openid-configuration` and uses the endpoints listed there. The browser opens the authorization and logout endpoints; the Baton **server** calls the discovery, token and userinfo endpoints. All of them use the hostname Keycloak advertises (`KC_HOSTNAME`), so that one name must resolve and be reachable from people's browsers **and** from the Baton server container. A Keycloak that advertises `localhost` or an internal-only name breaks one of the two. Check from the server:

```sh
docker compose -f deploy/docker-compose.prod.yml exec server curl -fsS https://sso.example.com/realms/corp/.well-known/openid-configuration
```

### Verified email

Mark users' email as verified (**Users → user → Email verified**), or turn on the realm's **Verify email** action so people confirm it themselves. Keycloak 26 requires a first and last name in the default user profile; a user without them is asked to fill them in at sign-in. Do not let people edit their own email in a realm where it is then treated as verified.

Other providers: Okta and Google send `email_verified` by default. Microsoft Entra ID does not send it from its userinfo endpoint by default; configure the tenant so the claim is present and `true` only for addresses your directory controls, then check with a test account before rolling out. Without it every Entra sign-in fails with `email_not_verified`.

## Baton settings

In `deploy/.env.prod`:

```sh
BATON_APP_URL=https://baton.example.com
BATON_OIDC_ISSUER_URL=https://sso.example.com/realms/corp
BATON_OIDC_CLIENT_ID=baton
BATON_OIDC_CLIENT_SECRET=<client secret>
BATON_OIDC_DISPLAY_NAME=Company SSO

# Who may create an account on first sign-in
BATON_ALLOW_SIGNUP=false
BATON_ALLOWED_EMAIL_DOMAINS=example.com

# Optional: allow only single sign-on
BATON_EMAIL_CODE_LOGIN=false
```

- `BATON_OIDC_ISSUER_URL` is the realm URL, without `/.well-known/...`.
- `BATON_OIDC_DISPLAY_NAME` is the button label (`Sign in with Company SSO`).
- `BATON_ALLOW_SIGNUP`, `BATON_ALLOWED_EMAILS` and `BATON_ALLOWED_EMAIL_DOMAINS` apply to provider sign-in as they do to email codes. People with a pending invitation can always create their account.
- `BATON_EMAIL_CODE_LOGIN=false` turns off email-code sign-in: the sign-in page shows only the provider buttons and the server refuses to send or accept sign-in codes. The server refuses to start with it off unless OIDC or GitHub is fully configured. The command line still signs in through the browser (`baton login`), and deleting an account is still confirmed with a code sent to its email, so keep mail delivery configured.
- **The desktop app cannot sign in with single sign-on yet.** It offers email codes only; with `BATON_EMAIL_CODE_LOGIN=false` its sign-in screen tells people to use Baton in a browser instead.

Restart the server after changing these values.

## Verifying the setup

1. `curl https://baton.example.com/api/auth/providers` lists `{"id":"oidc","name":"Company SSO"}`, and `email_code` matches your setting.
2. In a private browser window, sign in with a test user. You land back in Baton; **Settings → Profile → Devices and sessions** shows the session.
3. Sign out. The browser passes through Keycloak and returns to the Baton sign-in page; signing in again asks for the Keycloak password.
4. Try a user whose email is not verified: the sign-in page explains it, and the server log has a `sign-in failed` line with `reason=email_not_verified`.
5. Run `baton login` on a workstation: the browser opens, you sign in through Keycloak, and the command line reports the account.

## Sign-in page errors

A failed sign-in returns to `/login?error=<code>`. The server logs `sign-in failed` with `provider`, `reason` and, where there is one, `upstream_status`. It never logs the authorization code, tokens, the client secret or the state.

| Code | Meaning | What to check |
| --- | --- | --- |
| `cancelled` | The person cancelled or declined at the provider. | Nothing; they can try again. |
| `state_invalid` | The sign-in took more than 10 minutes, was finished in another browser, or the state cookie was lost. | Cookies blocked for the Baton site, or `BATON_APP_URL` not matching the address people use. |
| `email_not_verified` | The provider did not say the email is verified. | The user's email verification in the provider; the claim for Entra ID. |
| `signup_not_allowed` | No Baton account has this email and sign-up is not allowed for it. | Invite the person, or adjust `BATON_ALLOWED_EMAIL_DOMAINS`. |
| `provider_error` | The provider refused Baton's request or answered something Baton cannot use. | Client secret, standard flow enabled. `upstream_status` in the log (for example 401 for a wrong secret). |
| `provider_unavailable` | Baton could not reach the provider, it timed out, or it answered with a 5xx or 429. | The hostname Keycloak advertises is reachable from the server; Keycloak is up. |
| `not_configured` | This provider is not configured on the server. | The `BATON_OIDC_*` variables. |
| `server_error` | Baton failed internally. | The server log line with the same time. |

With a redirect URI that does not match or a disabled client, the browser stops on Keycloak's own error page ("Invalid parameter: redirect_uri", "Client disabled") and never returns to Baton, so there is no error code: check the client's redirect URI and whether it is enabled.

A retry after a failed sign-in signs the same Keycloak user in again, because the Keycloak session is still open. Someone who signed in with the wrong account has to sign out of Keycloak first.

## Offboarding checklist

1. **Disable the person in Keycloak** (the **Enabled** switch on the user's page) and end their Keycloak sessions (**Users → user → Sessions → Logout all sessions**). This stops new sign-ins. Do this first: removing someone in Baton or using **Sign out everywhere** does not end their Keycloak session, and while they are still enabled in Keycloak they can sign back in to Baton without a password.
2. **Remove them from every Baton workspace** (**Settings → Members and invites → Remove**). When the last membership ends, Baton revokes all of the account's sessions and personal access tokens in the same step, deletes its unused executor setup tokens, and closes its browser and executor connections. Their command line and executors stop.
3. If they must stay a member for a while (for a handover), use **Sign out everywhere** on the same page instead. It revokes the same credentials without removing them. Only someone who is an owner or administrator of every workspace the person belongs to, and whose role is not below theirs in any of them, can do this.
4. Check **Runtimes**: their machines are offline.
5. **Before giving the email address to someone else**, deal with the old Baton account: because accounts are matched by verified email, the new holder would sign in to it, with its name and authorship. Have the leaver delete their account (**Settings → Profile → Delete account**) before they go, or do not reuse the address.
