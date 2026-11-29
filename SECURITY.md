# Security Policy

## Reporting a Vulnerability

**Please do NOT open public GitHub issues or discussions for suspected security vulnerabilities.**

Report security vulnerabilities privately through [**GitHub Security Advisories**](https://github.com/pant0m/baton/security/advisories/new).

When submitting a report, please include:

- Affected component(s) (`server`, `baton` CLI / `baton daemon`, `@baton/web`, or agent adapters) and version/commit SHA.
- Deployment configuration relevant to the issue (without sharing real secrets or tokens).
- Minimal, reproducible steps or proof-of-concept demonstrating the impact.

We will acknowledge receipt of your report promptly, work with you to validate and remediate confirmed vulnerabilities, and coordinate public disclosure once a fix is available.

---

## Security Architecture & Operational Boundaries

Baton coordinates work across a control-plane server (`baton-server` + Web UI) and one or more user-operated execution daemons (`baton daemon`). Operators deploying Baton or connecting execution machines must understand and enforce the following security boundaries.

### 1. No Agent OS Sandbox

Baton **does not provide an OS-level sandbox** around agent runs, and intentionally avoids cosmetic "permission tiers" that imply isolation Baton cannot enforce.

- `baton daemon` executes configured agent CLIs (`pi`, `claude`, `codex`, `grok`), MCP server commands, and scripts bundled inside attached skills with the **full OS user permissions** of the account running `baton daemon`.
- **Operational guidance**:
  - Run `baton daemon` inside a **dedicated unprivileged OS user, container, or virtual machine** rather than a personal workstation account holding unrelated SSH keys, cloud credentials, or personal data.
  - Restrict directory browsing and local workspace binding to dedicated project trees using `--browse-root <dir>`.
  - Review and attach **only trusted skills and MCP servers**—skills may contain executable scripts that run directly on the daemon host.

### 2. Local Credential Isolation

Model provider credentials remain on the execution machine and are never centralized on the Baton Server:

- Baton Server **never uploads, stores, or refreshes** model provider OAuth tokens, subscription sessions, or local CLI credential files.
- Provider readiness checks (`providers.status` via `pi`, `claude`, `codex`, or `grok`) run locally on `baton daemon` and report only non-sensitive metadata (readiness state, auth method category, reason code, expiration timestamp, and available model count).
- Local CLI configuration and MCP server secrets stored on the execution machine are merged locally by `baton daemon` at runtime without being transmitted upstream.
- Workspace/agent environment variable values and server-stored MCP headers configured through Baton's UI are stored at rest in PostgreSQL for self-hosted convenience, while public read APIs and run context receipts expose **only sorted key names and counts**, never secret values.

### 3. Scoped, Ephemeral Run Tokens

Every agent run is issued a short-lived, least-privilege `BATON_RUN_TOKEN`:

- Bound strictly to a **single run ID, workspace, and agent** (and constrained to either its issue scope or chat scope). Server handlers derive actor identity from the verified token rather than trusting request body fields.
- Passed **exclusively via subprocess environment variables**—never written into prompts, repository files, persistent CLI config, or server/daemon logs.
- Automatically **redacted** from captured CLI diagnostics, error messages, and run output streams, and **revoked immediately** as soon as the run completes, fails, or is cancelled.

### 4. Development Mode Warning & Network Exposure

- **`BATON_DEV_VERIFICATION_CODE=888888`** (set in `.env.example` for local setup) allows anyone who can reach the login endpoint to sign in as any email address using a fixed code. Baton restricts this setting strictly to loopback hosts (`127.0.0.1` / `localhost` / `::1`).
- **Never expose development mode to untrusted networks** (including via reverse proxies or tunnels that forward external traffic to loopback).
- For non-local deployments, always run with:
  - `BATON_ENV=production` behind TLS (**HTTPS** / `wss://`) and explicit `BATON_APP_URL` / `BATON_ALLOWED_ORIGINS`
  - Strong random `BATON_JWT_SECRET` (32+ random bytes)
  - `BATON_DEV_VERIFICATION_CODE` unset
  - Access restricted via `BATON_ALLOW_SIGNUP=false`, `BATON_ALLOWED_EMAILS`, or `BATON_ALLOWED_EMAIL_DOMAINS` (and network-level access controls such as a VPN or zero-trust proxy while built-in email delivery is not configured)

### 5. Verified Binary Updates

Both manual CLI self-updates (`baton update`) and daemon binary updates verify cryptographic integrity before execution:

- Downloaded binaries are verified against expected **SHA-256 digests** (`X-Baton-SHA256` response header and/or `SHA256SUMS` release manifests) prior to staging and atomic executable replacement.
- Any checksum mismatch aborts the update immediately and removes temporary staging files without modifying the installed binary.
