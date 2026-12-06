# Issue Done Checks Implementation Plan

**Goal**  
An issue can carry up to three done checks (name, command, timeout). The executor runs them with the project checks before the run completes, takes a baseline before the agent starts on the issue's first run, and reports both in the run's verification results. Members see and edit them in the issue sidebar, the CLI and the MCP tools.

**Architecture**  
Extend the existing verification path instead of adding a parallel one. The issue row gets one JSON column. The claim bundle carries the checks and a baseline flag; the executor merges them into the effective verification policy as blocking, repairable checks, and runs them once more before the agent starts when asked. Each result carries `source: "issue"`, baseline results also `baseline: true`, and both travel in the existing finish request. The issue detail derives each check's latest result and baseline from the issue's runs, so run finishing writes nothing new to the issue row and no lock order changes.

**Spec**  
docs/superpowers/specs/2026-12-06-evidence-of-done-design.md, section 4.4. The recommended choices in section 8 are approved.

## Task 1 — Storage and validation

- Migration 107 adds `issues.done_checks jsonb` (null means none).
- Test a pure function that normalises done checks with the project check rules (name, command, timeout 5 to 600 seconds, default 120), at most three, unique names, and keeps each check's `set_at` while its name and command stay the same.

## Task 2 — Permissions and API

- Test in the service: a member sets, replaces and clears done checks on create and update; a guest is refused; a run token is refused on the issue its own run works on and may set them on an issue it creates.
- Browser routes accept `done_checks` on create and update; validation errors use field `done_checks`.
- The issue detail returns `done_checks` with each check's latest result and whether it passed at the baseline, counting only results from runs claimed after the check was last set.

## Task 3 — Claim bundle and executor

- Test the claim: the bundle carries the issue's done checks, and asks for a baseline only when no other run of the issue has started.
- Test the executor: done checks join the effective policy as blocking, repairable checks marked as coming from the issue and are not deduplicated against project checks; with a baseline flag they run once before the agent starts and their results are reported with `baseline: true`; results keep within the 50-result limit.
- Finishing a run keeps `source` and `baseline` on stored results and refuses unknown sources. Passed-check counts ignore baseline results.

## Task 4 — CLI and MCP

- `baton issue create|update --done-check 'NAME[:TIMEOUT]=COMMAND'` (repeatable, replaces the list) and `baton issue update --clear-done-checks`.
- `baton_create_issue` and `baton_update_issue` accept `done_checks`.

## Task 5 — Interface

- zod parsing for `done_checks` on the issue detail and the verification result fields, with tests for malformed server data.
- A lazily loaded "done checks" section in the issue sidebar: list, latest result, baseline note, edit form for members.
- Run detail verification table marks results from the issue and baseline results.

## Task 6 — Document and verify

- Update both READMEs and `docs/architecture/design.md` where they describe verification checks.
- Add an e2e flow: a member sets a done check, a fake executor run fails it once and passes it after repair, and the sidebar shows the latest result.
- Run typecheck, lint, lint-rule tests, the core and views unit tests, the Go tests of the touched packages with `-race`, the migration tests and the touched Playwright specs against an isolated PostgreSQL 17 instance.
