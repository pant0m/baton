# Contributing to Baton (接力)

Thank you for your interest in contributing to **Baton (接力)**! Baton is a workflow-driven collaboration platform where humans, AI agents, and multi-agent squads hand off issues across structured workflow states.

Before making non-trivial or cross-layer changes, please review the repository's engineering specifications and architecture decision records:

- **[AGENTS.md](AGENTS.md)** — Authoritative repository conventions: boundaries, data rules, wire contracts, and testing rules. Row lock sequences live in [docs/architecture/lock-order.md](docs/architecture/lock-order.md).
- **[docs/architecture/governance-ledger.md](docs/architecture/governance-ledger.md)** — Architecture governance principles and ADRs enforced across the codebase.

---

## Prerequisites

Make sure the following tools are installed on your machine:

- **Docker** & **Docker Compose** (for PostgreSQL 17)
- **Go 1.27+**
- **Node.js 22+**
- **pnpm 10+** (`corepack enable` will automatically use the version pinned in `package.json`)

---

## Local Development Setup

1. **Install dependencies:**

   ```sh
   pnpm install
   ```

2. **Configure your environment:**

   Copy `.env.example` to `.env` and set a `BATON_JWT_SECRET` of at least 32 bytes:

   ```sh
   cp .env.example .env
   # Generate a 32-byte secret and assign it to BATON_JWT_SECRET in .env:
   openssl rand -hex 32
   ```

3. **Start, inspect, and stop the local stack:**

   ```sh
   make up       # Starts PostgreSQL, runs migrations, and launches Baton Server + Web UI
   make status   # Checks status and local URLs of running services
   make down     # Stops the local development stack
   ```

   By default, the Web UI runs at `http://127.0.0.1:3000` and the API server runs at `http://127.0.0.1:8080` (using PostgreSQL on `127.0.0.1:5433`).

---

## Architecture & Guardrails

Baton enforces strict architectural invariants via automated Go `archtest`, SQL catalog checks, runtime `pgx.QueryTracer` assertions, ESLint boundary rules, and import-graph cycle tests. If a guardrail fails, fix the design or code rather than weakening the check.

### Monorepo & Server Layering

- **Frontend packages**:
  - `packages/core` — Headless API client, Zod boundary schemas, TanStack Query keys/invalidation recipes, and Zustand UI stores. Must not depend on UI libraries, `react-dom`, `next/*`, or `process.env`.
  - `packages/ui` — Reusable UI primitives and design tokens. Must not contain business logic or import `@baton/core`.
  - `packages/views` — Feature views and domain components (`views -> core + ui`), with internal layering strictly ordered `shared -> platform -> i18n` and zero circular imports between feature folders.
  - `apps/web` — Next.js App Router entrypoints and framework-specific wiring only.
- **Go backend (`server/`)**:
  - Request flow strictly follows `router -> middleware -> handler -> service -> sqlc -> PostgreSQL` without skipping layers.
  - `baton daemon` and `baton` CLI communicate with the server exclusively via `server/pkg/protocol` and token-authenticated HTTP/WebSocket endpoints—never via direct database access.
  - Agent CLI specifics (`pi`, `claude`, `codex`, `grok`), subprocess management (`server/pkg/agent/internal/cliproc`), and dialect normalization are isolated inside `server/pkg/agent` (wired once in `server/pkg/agent/catalog`).

### Database, Migrations & Lock Ordering

- **Append-only SQL migrations**: Files in `server/migrations` are immutable once merged (enforced by a SHA-256 checksum manifest). Always add a new numbered migration pair rather than editing historical migrations.
- **Zero foreign keys**: Referential integrity and cascading cleanups are enforced explicitly inside application transactions rather than PostgreSQL foreign key constraints.
- **Row lock ordering**: Every multi-statement transaction must acquire table locks monotonically in the `lockRanks` order verified at runtime by `internal/testutil/lockorder.go` (with `members` locked only before any ranked table). See [docs/architecture/lock-order.md](docs/architecture/lock-order.md) for exact per-operation lock sequences.
- **Generated SQL code**: After editing hand-written SQL in `server/pkg/db/queries`, regenerate type-safe Go code with:

  ```sh
  make sqlc
  ```

### Localization & UI Copy

- Code identifiers, comments, and commit messages are written in **English**.
- All user-facing UI strings live in `packages/views/i18n/catalog` and are read through `t()`. The ESLint rule `baton/no-cjk-outside-i18n` forbids CJK literals outside the i18n catalog.

### Safe, Deterministic Agent CLI Testing

- Automated tests **must never** discover or invoke real, paid agent CLIs installed on the developer's machine by default; tests use deterministic fake CLI executables instead.
- Real agent smoke tests are isolated behind build tags and run **only** when `BATON_RUN_REAL_AGENT_SMOKE=1` is explicitly set.

---

## Verification Before Opening a Pull Request

During iteration, run the narrowest relevant suite first (`make test`, `pnpm typecheck`, `pnpm lint`, `pnpm test`). Before opening or updating a pull request, run the full verification gate:

```sh
make check
```

`make check` executes:

1. **Go `-race` test suite** (`make test`, including `archtest`, migration guardrails, and `lockorder` tracing)
2. **TypeScript typechecking** (`pnpm typecheck` across workspaces and E2E)
3. **ESLint & architectural boundary rules** (`pnpm lint` with `--max-warnings 0`)
4. **Boundary/cycle rules, fake CLI smoke tests, and Vitest unit tests** (`pnpm test`)
5. **Next.js production build** (`pnpm build`)
6. **Playwright end-to-end suite** (`pnpm test:e2e`)

If you change user-visible behavior, configuration flags, or defaults, update the relevant documentation in the same pull request.

---

## Commit & Pull Request Conventions

- Use **Conventional Commits** in English:
  - `feat:` — New user-facing or protocol capability
  - `fix:` — Bug fix (include a regression test that fails without the fix)
  - `docs:` — Documentation-only changes
  - `refactor:` — Internal restructuring without behavior change
  - `test:` — Adding or tightening automated tests
- Keep commits **focused and single-purpose**—one logical change per commit.
- Open an issue or discussion first if you are proposing a large architectural change or new cross-layer subsystem so we can align on the design before implementation.

By contributing to Baton, you agree that your contributions will be licensed under the [Apache License, Version 2.0](LICENSE).
