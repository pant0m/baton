## Summary

<!-- Briefly describe what changed and why. Link related issues if applicable (e.g. Closes #123). -->

## Verification

<!-- Check the suites you ran locally and note anything skipped or environment-specific. -->

- [ ] `make check` passed locally (Go `-race` tests, typecheck, ESLint, boundary/cycle tests, Vitest, Next.js build, and Playwright E2E)
- [ ] Added or updated automated tests (including a failing-first regression test for bug fixes)
- [ ] Tests do not invoke real paid agent CLIs unless `BATON_RUN_REAL_AGENT_SMOKE=1` is explicitly set
- [ ] If SQL queries or migrations changed: ran `make sqlc` and kept `server/migrations` append-only with zero foreign keys

## Documentation & Architecture Checklist

- [ ] Preserved package/server boundaries, canonical `RunEvent` contracts, and transaction lock ordering (`docs/architecture/lock-order.md`)
- [ ] Kept all user-facing UI copy inside `packages/views/i18n/catalog` via `t()`
- [ ] Updated `README.md`, `AGENTS.md`, or architecture docs if user-visible behavior, CLI flags/exit codes, or settings changed
