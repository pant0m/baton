# Baton Architecture Governance Ledger & ADRs

This document tracks the systematic architecture entropy-reduction, normalization, and complexity-governance waves executed on branch `arch/entropy-governance`.

## Core Principles Enforced
1. **Single Source of Truth (SSOT)**: Every domain enum, capability descriptor, query key, design token, and lock rank has one authoritative definition.
2. **Canonical Implementation**: One implementation per responsibility (`internal/cliproc` for agent subprocesses, `protocol.RunEvent` + `@baton/core` `normalizeRunEvents` for run streams, `@baton/ui` primitives for shared UI controls, `i18n` single `t()` catalog).
3. **Deep Modules & Deletion Test**: Every retained abstraction hides real complexity; pass-through wrappers and dead exports are deleted along with full caller migration.
4. **Enforceable Architecture**: Every invariant is backed by automated Go `archtest` / SQL catalog / `QueryTracer` lock-order checks or ESLint / contract tests in `make check`.

## Architecture Decision Records (ADRs)
- **ADR-01 — Forward Migration `036` & Zero-FK Catalog Guardrail**: Drop `workspace_usage_budgets_workspace_id_fkey` via `036_drop_usage_budget_fk` (preserving append-only history per `AGENTS.md`) and enforce `pg_constraint` zero-FK + static SQL lint in tests.
- **ADR-02 — Runtime Lock-Order Verification via `pgx.QueryTracer`**: Parse SQL lock statements in `internal/testutil` and assert strict monotonic lock acquisition across ranks `1..12` plus the `members` pre-lock rule on every DB test.
- **ADR-03 — Unified Subprocess, Security & Engine Registry**: Migrate `pi` onto `pkg/agent/internal/cliproc`, unify MCP secret decoding & JSON redaction in `pkg/agent`, and drive CLI discovery/flags/UI badges from a single engine descriptor registry.
- **ADR-04 — Canonical `RunEvent` Contract with Read-Time Legacy Support**: Emit typed canonical `RunEvent` payloads from all 4 adapters (`pi`, `claude`, `codex`, `grok`), fix `service/chat.go` partial-output reconstruction for non-Pi engines, and replace duplicated view stream parsers with `@baton/core` `normalizeRunEvents`.
- **ADR-05 — Service Transport Inversion & Handler Normalization**: Invert `service -> daemonws` via narrow interfaces, unify path UUID parsing, `X-Baton-Truncated` responses, strict JSON field decoding, and domain error mapping without breaking wire contracts.
- **ADR-06 — Frontend Cache Ownership, Unified i18n & UI Primitives**: Centralize query keys and invalidation recipes in `@baton/core` (forbidding cache mutations in `views`), unify the 5 fragmented i18n dictionaries into one type-safe `t(key, values?)` catalog + `format.ts`, and promote repeated `CopyButton`, `IconButton`, `DataTable`, and modal lifecycle patterns into `@baton/ui`.

## Pending Product / Breaking-Contract Decisions (Preserved Compatibly)
1. **Wire error code alias (`validation` vs `validation_error`)**: Preserved on existing endpoints for backward compatibility; client error helpers accept both.
2. **CLI exit code taxonomy**: Preserved exit code `1` on command error pending CLI contract decision.
3. **Historical `run_events` table data rewrite**: Handled transparently via single canonical read-time normalizer rather than mutating historical rows.

## Wave Progress
- [x] Wave 0: Baseline verification (`a334105`) & 3-track full-codebase audit
- [x] Wave 1: Schema remediation (`036`), lock-order tracer, Go `archtest`, dead-code deletion, `@baton/ui` `CopyButton`, settings registry & Node 22 toolchain guardrails (`ab418d7`..`bf06965`) + Plan 18C engine-aware mid-run steering sync
- [x] Wave 2: Canonical `RunEvent` protocol, `pi` -> `cliproc` migration, unified agent security & capability registry, Daemon `gitRunner` & CLI output sanitization
- [x] Wave 3: Backend domain SSOT, `service`/`daemonws` decoupling, `realtimePayload` exhaustiveness & handler normalization
- [x] Wave 4: `@baton/core` query keys, entity invalidation recipes, explicit workspace scope/signal & modular API endpoints
- [x] Wave 5: Unified type-safe i18n + `format.ts`, `@baton/ui` primitives (`IconButton`, `DataTable`, `useModalDialog`), `views/shared` boundaries & theme boot contract
- [ ] Wave 6: Independent review + full `make check` sign-off
