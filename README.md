# Baton (接力)

[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![CI](https://github.com/pant0m/baton/actions/workflows/ci.yml/badge.svg)](https://github.com/pant0m/baton/actions)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](server/go.mod)
[![Node >=22](https://img.shields.io/badge/Node-%3E%3D22-339933?logo=node.js&logoColor=white)](package.json)

English | [简体中文](README.zh-CN.md)

**Baton (接力)** is a workflow-driven human and multi-agent collaboration platform. Humans, local CLI coding agents (`Pi`, `Claude Code`, `Codex`, `Grok`, and `PraisonAI` with local `Ollama` / `vLLM` / `LM Studio`), and coordinated agent squads hand off issues across customizable Kanban stages, blocker graphs, human review gates, and isolated Git worktrees — while keeping your model subscriptions, local LLMs, and API credentials strictly on your own machines.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/baton-architecture-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/baton-architecture-light.svg">
    <img alt="Baton System Architecture" src=".github/assets/baton-architecture-light.svg" width="100%">
  </picture>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/baton-workflow-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/baton-workflow-light.svg">
    <img alt="Baton Human and Agent Handoff Pipeline" src=".github/assets/baton-workflow-light.svg" width="100%">
  </picture>
</p>

---

## Key Capabilities

- **Workflow Handoffs, Dependencies & Human Review Gates**
  - Define workspace-wide status libraries and per-project custom workflows where entering a stage automatically hands off the issue to a member, an agent, or a squad with stage-specific instructions.
  - Model DAG blocker dependencies (`Waiting on N`): automatic runs hold until upstream blockers finish, then wake automatically.
  - Enforce **Human Review Gates** on critical workflow stages with frozen acceptance criteria, signed delivery comment/summary snapshots, and a dedicated **Awaiting My Review** inbox.
  - Save personal or workspace-shared filter/layout/column presets as **Saved Views** per issue board or project.
- **Multi-CLI & Offline Local Model Execution Daemons Across Unlimited Machines**
  - Connect any number of laptops, workstations, or remote dev boxes to a single workspace via outbound HTTP/WebSocket connections (plus HTTP polling fallback — zero inbound firewall ports required).
  - A single `baton daemon` probes and registers `pi`, `claude`, `codex`, `grok`, and `praisonai` (`praisonai-code`) concurrently as distinct runtimes.
  - **Offline & Local LLM Support via `PraisonAI`**: Pair `praisonai-code` with local model servers (`Ollama`, `vLLM`, `LM Studio`) for air-gapped or zero-API-cost agent execution alongside cloud coding CLIs.
  - **Zero server-side model API keys**: Baton never stores or proxies your LLM provider credentials; agents execute using the local CLI logins, local model servers, and environment on each worker machine.
- **IDE Integration via Built-in MCP Server (`baton mcp`)**
  - Expose your Baton workspace (issues, status transitions, review deliveries, comments, agents, squads, and projects) directly to any MCP-compatible IDE or assistant via `baton mcp serve`.
  - One-command setup with `baton mcp connect <cursor|claude-desktop|claude-code|vscode|windsurf>`.
- **Parallel Git Worktree Isolation**
  - Bind local directories on execution machines in either **`in_place`** mode (serial queued execution on the working tree) or **`worktree`** mode (concurrent isolated Git worktrees).
  - In `worktree` mode, uncommitted working-tree changes are replayed into an isolated worktree before launch, agent changes are automatically committed to `baton/<agent>/<issue>` (reused across follow-up runs on the same issue), and any leftover dirty files after agent-authored commits are preserved under a hidden Git ref so work is never lost.
- **Agent Squads & Live Mid-Run Steering**
  - Assemble multi-agent **Squads** operating in **Leader-Dispatch** or **Peer-Handoff** mode, with built-in loop protection that automatically escalates back to the squad lead after 3 back-and-forth rounds between the same pair or 20 handoffs on an issue within 24 hours.
  - `@`-mention a busy agent in issue comments to **steer mid-run** (`Pi` via live RPC confirmation; `Claude Code` via streaming input with 2-minute echo verification and automatic fallback withdrawal) or queue cleanly for the next run (`Codex` and `Grok` single-turn engines).
- **Private Agent Chats, Global Quick-Chat Drawer (`⌘J` / `Ctrl+J`), & Interactive 3-Step Workspace Setup Guide**
  - Start 1:1 creator-private streaming sessions with any agent, and promote any chat message directly into a tracked workspace issue with one click.
  - Summon the non-modal **Quick-Chat Drawer** (`⌘J` on macOS / `Ctrl+J` on Windows & Linux) from any page — sharing live streams and unsent drafts with the full chat view, and optionally attaching the current issue as context.
  - New workspaces open with an interactive **3-Step Quickstart Card** (1. Connect machine → 2. Create or 1-sentence-generate an agent → 3. Dispatch first issue) alongside a global `⌘K` / `Ctrl+K` command palette.
- **Token/Cost Analytics, Workspace Budgets, Live Provider Readiness & Run Context Receipts**
  - Track daily, per-model, and per-agent token consumption and CLI-reported USD costs (strictly separating public issue runs from private chats), with configurable 7-day / 30-day workspace budgets (80% warning / 100% over-budget indicators).
  - Inspect live **Provider & Subscription Readiness** (`OAuth`, `API Key`, expiration, model count) directly from online runtimes without transmitting credentials.
  - Manage a 4-source **Skill Library** (manual editor, file/ZIP upload, GitHub import, or runtime discovery) and 3-tier **MCP Server** merging (`Agent Private > Workspace Shared > Local CLI`), backed by two-phase redacted **Run Context Receipts** on every run.
- **Multi-OS Releases, Native Desktop Client & Built-in Auto-Update**
  - **Baton Desktop (`apps/desktop`)**: Native Electron client for macOS, Windows, and Linux sharing 100% of `@baton/views` with a local loopback reverse-proxy bridge, dynamic server switcher, System Tray (`Alt+Space` global toggle), **Native OS Notifications** (with click-to-navigate deep links and test notification controls), zero-CLI built-in `baton daemon` supervision (automatic token provisioning via OS-encrypted `safeStorage`), and in-app `electron-updater` Auto-Update under **Settings → Desktop Client** (`设置 → 桌面客户端`).
  - Cross-compiled single-binary CLI & daemon for **6 OS/architecture targets** (`darwin/arm64`, `darwin/amd64`, `linux/amd64`, `linux/arm64`, `windows/amd64`, `windows/arm64`).
  - Dual-source SHA-256 verified `baton update`, **idle-draining `baton daemon` self-update** (finishes active runs before in-place `exec` restart), and one-command `make update` for self-hosted servers.

---

## Quick Start

### Prerequisites

- **Docker** & **Docker Compose** (for PostgreSQL 17)
- **Go 1.27+**
- **Node.js 22+** & **pnpm 10+**

### Launch Locally

```sh
pnpm install
cp .env.example .env
openssl rand -hex 32
```

Paste the generated hex secret into `BATON_JWT_SECRET` inside `.env`, then start PostgreSQL, migrations, the Go server, and the web app:

```sh
make up
```

Open the `Web` URL printed in the terminal (default: `http://127.0.0.1:3000`), enter any valid email address, sign in with the local dev verification code **`888888`**, and create your workspace.

```sh
make status   # Check local PostgreSQL, API server, and web process status
make down     # Stop processes started by this local environment
```

**Custom Ports & Reverse Proxies**:
- If port `8080` (API) or `3000` (Web) is in use, set `BATON_PORT` and `BATON_WEB_PORT` in `.env`, and update `BATON_APP_URL` accordingly (e.g., `http://127.0.0.1:3001`). Always open the exact hostname configured in `BATON_APP_URL` so auth cookies match.
- If a reverse proxy does not forward WebSocket upgrades on `/api/realtime`, set `NEXT_PUBLIC_BATON_REALTIME_URL` (same hostname) at web build time and list extra origins in `BATON_ALLOWED_ORIGINS`.

> [!IMPORTANT]
> **Local & Trusted-Network Security Note**: Setting `BATON_DEV_VERIFICATION_CODE=888888` in `.env` allows anyone who can reach the login page to sign in as any email address, and requires loopback hostnames (`127.0.0.1` / `localhost`) for `BATON_HOST` and `BATON_APP_URL`. Removing it generates random codes written to the server log. Baton does not currently include an outbound email gateway or session revocation for untrusted public-internet multi-tenancy — run it on localhost, a private LAN, or behind an authenticated VPN / tunnel.

---

## Installing `baton` CLI & Connecting Execution Machines

### 1. Install `baton`

Once your server has built distribution binaries (`make cli-dist`, or `make cli` for your host OS), any worker machine can install the matching binary directly from your Baton server or from [GitHub Releases](https://github.com/pant0m/baton/releases):

- **macOS & Linux (POSIX Shell)**:
  ```sh
  curl -fsSL <SERVER_URL>/api/cli/install.sh | sh
  ```
- **Windows (PowerShell)**:
  ```powershell
  irm <SERVER_URL>/api/cli/install.ps1 | iex
  ```

#### Supported Release Targets

| Operating System | Target (`GOOS/GOARCH`) | Release Archive |
| --- | --- | --- |
| macOS (Apple Silicon) | `darwin/arm64` | `baton_<version>_darwin_arm64.tar.gz` |
| macOS (Intel) | `darwin/amd64` | `baton_<version>_darwin_amd64.tar.gz` |
| Linux (x64) | `linux/amd64` | `baton_<version>_linux_amd64.tar.gz` |
| Linux (ARM64) | `linux/arm64` | `baton_<version>_linux_arm64.tar.gz` |
| Windows (x64) | `windows/amd64` | `baton_<version>_windows_amd64.zip` |
| Windows (ARM64) | `windows/arm64` | `baton_<version>_windows_arm64.zip` |

### 2. Connect an Execution Machine

Install and authenticate at least one supported coding CLI (`pi`, `claude`, `codex`, `grok`, or `praisonai-code` backed by local `Ollama` / `vLLM` / `LM Studio`) on the machine, then run `baton setup`:

```sh
# Same machine (interactive browser auth + workspace selection + background daemon)
baton setup --workspace <workspace-slug>

# Remote worker machine (headless API token auth)
baton setup --server-url <SERVER_URL> --token --workspace <workspace-slug>
```

#### Offline & Local Model Execution (`PraisonAI` + `Ollama` / `vLLM` / `LM Studio`)

Baton natively supports **`PraisonAI`** (`praisonai-code`) so agents and squads can run against local open-weight models without cloud API dependencies:

```sh
# Example: local Ollama runtime with praisonai-code
ollama pull qwen2.5-coder:32b
pip install praisonai-code

# Start baton daemon (automatically discovers praisonai-code alongside cloud CLIs)
baton daemon start -d --clis praisonai
```

You can point agents at any local `Ollama`, `vLLM`, or `LM Studio` OpenAI-compatible endpoint via agent environment variables or your local `praisonai-code` configuration — all model traffic stays strictly on the worker machine.

### 3. Manage `baton daemon` & System Autostart

```sh
baton daemon start -d --machine-name "dev-macbook" --browse-root "$HOME/projects" --max-concurrency 2
baton daemon status
baton daemon logs -f
baton daemon stop

# Configure login/boot autostart (LaunchAgent on macOS, user systemd unit on Linux)
baton daemon autostart enable
baton daemon autostart status
baton daemon autostart disable
```

Key flags for `baton daemon start`:
- `-d`, `--background`: Run detached in the background.
- `--machine-name`: Display name in the **Runtimes** UI (defaults to OS hostname).
- `--browse-root`: Root directory allowed for web folder browsing and local project resource binding.
- `--max-concurrency`: Concurrent agent runs on this machine (`1`–`16`, default `2`).
- `--clis`: Comma-separated subset of `pi,claude,codex,grok,praisonai` (probes all installed engines by default).
- `--pi-binary`, `--claude-binary`, `--codex-binary`, `--grok-binary`, `--praisonai-binary`: Explicit CLI binary paths (or `BATON_<ENGINE>_BINARY`).
- `--auto-update`: Override background self-update (`true`/`false`, or `BATON_AUTO_UPDATE=0`).

### 4. Connect Your IDE via MCP (`baton mcp`)

Run `baton` as a stdio Model Context Protocol (MCP) server so interactive IDE coding assistants can list issues, read acceptance criteria, post comments, submit review deliveries, and inspect agents or squads directly:

```sh
# One-command automatic MCP registration for supported IDEs & assistants
baton mcp connect cursor
baton mcp connect claude-desktop
baton mcp connect claude-code
baton mcp connect vscode
baton mcp connect windsurf

# Or launch the stdio MCP server directly in custom MCP client configs
baton mcp serve
```

---

## Auto-Update

### CLI Self-Update (`baton update`)

`baton update` fetches newer releases from either your connected Baton server (`/api/cli/version` + `/api/cli/binary`) or [GitHub Releases (`pant0m/baton`)](https://github.com/pant0m/baton/releases), verifies the SHA-256 checksum, and atomically swaps the executable (automatically renaming the active binary to `.old` on Windows):

```sh
baton update                           # Auto source: connected Baton server first, GitHub Releases fallback
baton update --check                   # Check for updates without modifying the binary
baton update --source server           # Update strictly to the connected Baton server's hosted version
baton update --source github           # Update from GitHub Releases (pant0m/baton)
baton update --force --restart-daemon  # Reinstall and trigger a background daemon restart
```

### Idle-Draining Daemon Auto-Update

`baton daemon` enables background update checks by default (`auto_update = true`):

```sh
baton config set auto_update true      # Enable persistent daemon auto-update (default)
baton config set auto_update false     # Disable persistent daemon auto-update
```

**Zero-interruption guarantee**: When `baton daemon` detects and verifies a newer binary, it stages the update on disk and immediately **stops claiming new runs** while keeping heartbeats and event streams alive for all in-flight agent runs. Only after active runs naturally drain to zero does the daemon restart — using an in-place `exec` syscall on Unix (preserving the same PID) or spawning the updated background process on Windows.

### Self-Hosted Server Upgrade (`make update`)

Upgrade a self-hosted Baton checkout in one command:

```sh
node scripts/self-update.mjs --check   # Check remote repository for available updates
make update                            # Pull latest commits, run DB migrations, rebuild CLI/web, and restart
```

### Desktop Client (`apps/desktop`) & In-App Auto-Update

Baton Desktop bundles the full workspace UI alongside a supervised sidecar `baton` daemon so you can connect a laptop or workstation without running terminal setup commands:

- **Zero-CLI Built-in Daemon**: Signing into a workspace automatically provisions a scoped desktop access token (encrypted via Electron `safeStorage`), enriches the login-shell `PATH` (`pi`, `claude`, `codex`, `grok`, `git`, `node`), and supervises `baton daemon` in the background.
- **Dynamic Server Switcher & Loopback Bridge**: Connect to a local (`http://127.0.0.1:8080`) or remote HTTPS Baton server and switch servers live from **Settings → Desktop Client** (`设置 → 桌面客户端`).
- **System Tray & Global Shortcut**: Minimizes to the System Tray while the built-in daemon is enabled and toggles window focus with `Alt+Space`.
- **Native System Notifications**: Fires OS-level notifications when issue or chat runs finish (`completed` / `failed`) or when an issue enters a **Human Review Gate**; clicking a notification focuses Baton Desktop and navigates directly to the target issue or chat. Manage the **Enable Native System Notifications** switch and **Send Test Notification** (`发送测试通知`) button in **Settings → Desktop Client** (`设置 → 桌面客户端`).
- **Desktop Auto-Update (`electron-updater`)**: Checks GitHub Releases (`pant0m/baton`) on startup and every 60 minutes when enabled, with one-click check, download progress, and restart-to-install inside **Settings → Desktop Client** (`设置 → 桌面客户端`).

> **macOS Gatekeeper Note (Unsigned Community Builds)**
> Community release `.dmg` builds are ad-hoc signed without an Apple Developer ID notarization ticket, so downloading via Safari/Chrome triggers macOS Gatekeeper (*"Apple could not verify 'Baton' is free of malware"*). You can either:
> 1. Install directly via terminal (bypasses browser quarantine automatically):
>    ```sh
>    curl -fsSL https://raw.githubusercontent.com/pant0m/baton/main/scripts/install-desktop-macos.sh | bash
>    ```
> 2. Or clear the quarantine attribute on an already-installed `/Applications/Baton.app`:
>    ```sh
>    xattr -cr /Applications/Baton.app
>    ```
>    (Alternatively, open **System Settings → Privacy & Security** and click **Open Anyway**.)

```sh
make desktop-build  # Build the Vite renderer SPA and Electron main/preload bundle
make desktop-dist   # Build 6-OS CLI sidecars and package native Electron installers (.dmg / .exe / .AppImage)
```

---

## CLI Reference & Exit-Code Contract

```sh
# Auth & workspace configuration
baton login                            # Browser OAuth-style local redirect login
baton login --token                    # Read API token from BATON_TOKEN or stdin
baton whoami
baton workspace list
baton workspace use <workspace-slug>
baton config get server_url

# Issues, reviews & comments
baton issue list --status todo --status in_progress --assignee me --limit 50
baton issue get BAT-12 --output json
baton issue create --title "Audit release pipeline" --description-file ./desc.md
baton issue status BAT-12 in_progress
baton issue status BAT-12 in_review --review-summary "All checks green"
baton issue assign BAT-12 agent:<agent-uuid>
baton issue comment add BAT-12 --body "Starting investigation"
baton issue comment list BAT-12

# Agents, squads, runtimes, projects, skills & IDE MCP
baton agent list
baton squad list
baton squad get <squad-uuid>
baton runtime list
baton status list
baton project list
baton skill import ./my-skill --on-conflict=rename
baton mcp serve
baton mcp connect <cursor|claude-desktop|claude-code|vscode|windsurf>
```

During automated runs, `baton daemon` injects a single-run `BATON_RUN_TOKEN`, `BATON_API_URL`, and `BATON_WORKSPACE_ID` exclusively into the agent subprocess environment (never into prompts, logs, or files). The server derives actor authorship strictly from the run token and revokes it as soon as the run finishes or is canceled.

### Stable Exit-Code Taxonomy (`server/internal/cli/exit.go`)

Scripts and coding agents can branch reliably on `baton` exit codes:

| Exit Code | Category | Meaning |
| --- | --- | --- |
| `0` | `ExitOK` | Command succeeded. |
| `1` | `ExitGeneral` | Network/I/O failure, conflict (`409`), rate limit, server error (`5xx`), or signal cancellation. |
| `2` | `ExitUsage` | Unknown command/flag, bad argument count, invalid flag/config value, no workspace selected, or HTTP `400` (`"validation"`). |
| `3` | `ExitAuth` | Not logged in, malformed/rejected token, personal login required, or HTTP `401` / `403`. |
| `4` | `ExitNotFound` | HTTP `404` (`"not_found"`) or unknown workspace slug. |

---

## Architecture & Verification

### Monorepo Layout

| Path | Responsibility |
| --- | --- |
| `server/` | Go 1.27 backend (`cmd/server`, `cmd/baton`, `cmd/migrate`), Chi handlers, 14-rank lock-ordered services, `sqlc` PostgreSQL queries, dual WebSockets, `pkg/protocol`, `baton mcp` IDE bridge, and `pkg/agent` CLI adapters (`pi`, `claude`, `codex`, `grok`, `praisonai`). |
| `packages/core/` | Headless TypeScript SDK (`@baton/core`): Zod-validated API client, TanStack Query keys & invalidation recipes, Zustand UI stores, and canonical `RunEvent` stream reconstruction. |
| `packages/ui/` | Reusable UI primitives and styling (`@baton/ui`), zero business or API coupling. |
| `packages/views/` | Domain feature modules (`@baton/views`), `shared → platform → i18n` boundaries, and unified `t()` localization catalog. |
| `apps/web/` | Next.js 16 App Router shell, layouts, and `/api/*` routing. |
| `apps/desktop/` | Electron desktop client (`@baton/desktop`): Vite SPA shell, loopback API/WebSocket proxy bridge, zero-CLI `baton daemon` supervisor, System Tray, and `electron-updater` packaging. |
| `e2e/` | Playwright end-to-end test suites using deterministic fake CLIs against an isolated `baton_e2e` database. |
| `scripts/` | Architectural import-cycle tests, ESLint boundary rules, fake CLI harnesses, release packaging, and `self-update.mjs`. |

### Build & Verification Suite

```sh
pnpm install
pnpm exec playwright install chromium
make db-up
make check          # Full gate: Go race tests + archtest + lock-order tracer, TS typecheck, ESLint, unit tests, production build, and Playwright E2E
```

Additional distribution & development targets:

```sh
make cli            # Build host-platform ./server/bin/baton
make cli-dist       # Cross-compile all 6 OS/arch CLI binaries for /api/cli/* hosting
make desktop-build  # Build @baton/desktop Vite renderer and Electron main process
make desktop-dist   # Build CLI sidecars and package native Electron desktop installers
make release-dist   # Build versioned .tar.gz / .zip archives + SHA256SUMS for GitHub Releases
pnpm test:e2e       # Run Playwright E2E suite standalone
```

---

## Documentation, Governance & License

- [System & Product Design Specification (中文)](docs/architecture/design.md)
- [Architecture Governance Ledger & ADRs](docs/architecture/governance-ledger.md)
- [Repository Engineering Rules (`AGENTS.md`)](AGENTS.md)
- [简体中文文档 (`README.zh-CN.md`)](README.zh-CN.md)
- [Contributing Guide](CONTRIBUTING.md)
- [Security Policy](SECURITY.md)
- Licensed under the [Apache License 2.0](LICENSE).
