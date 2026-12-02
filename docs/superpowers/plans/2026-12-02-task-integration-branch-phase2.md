# Task Integration Branch, Phase 2 Implementation Plan

**Goal:** Put finished child and prerequisite work in the next eligible run's working tree, including when completion wakes the parent before the child's final commit.

**Architecture:** Assemble optional issue relationships in the repeatable-read execution bundle. Resolve verified local branch ownership in the daemon, snapshot source tips under their task locks, and merge immutable commits before agent startup. Store child provenance in the existing state commit and outstanding identifiers in issue activity details.

**Tech stack:** Go, sqlc, PostgreSQL, Git, Zod and React.

**Spec:** `docs/superpowers/specs/2026-12-02-task-integration-branch-design.md` §§4.1, 4.3–4.8, 5–7.

## Global Constraints

Follow AGENTS.md. New fields are optional. Preserve the phase 1 paths when absent. Use no new tables or triggers. Keep the daemon task lock through delivery, acquire source locks outside the repo lock, and never wait for the parent. Preserve user checkouts, run history and dirty files. Only local commits on feat/task-branch-phase2. Use fake agents, isolated test databases and reserved gate ports.

## Review Focus

Check lock handoff after early completion, verified ownership under name collisions, the distinction between pre-merge diff base and agent start, merge-parent reachability, and unresolved index/marker handling including paths outside the resource subdirectory.

## File Structure and Tasks

### Task 1 — Execution relationships
**Files:** `server/pkg/protocol/bundle.go`, `server/internal/service/run_claim.go`, `server/pkg/db/queries/issues.sql`, `server/pkg/db/generated/issues.sql.go`, `server/internal/service/run_test.go`.
**Interface:** optional TaskRelationships with Parent, FinishedChildren, FinishedPrerequisites, SquadAssigned and Responsible. Issue references contain ID and identifier.

- [x] Test a real claim with done/open relationships, ownership and parent eligibility, run red.
- [x] Populate with unlocked workspace-scoped reads in the bundle transaction. Generate sqlc, run green and commit.

### Task 2 — Parent origin and delivery
**Files:** `server/internal/daemon/local_worktree.go`, `ship.go`, `local_worktree_test.go`, `ship_test.go`.
**Interface:** verified task branch lookup and persistent parentStarted flag. Capture dirty snapshots only for HEAD-origin branches.

- [x] Write real-Git tests for dirty parent start, continuation, child Ship suppression and merged-history secret scan. Run red.
- [x] Add state trailer, parent-tip planning and Ship guard. Verify tests and commit.

### Task 3 — Source integration and conflict delivery
**Files:** `server/internal/daemon/task_merge.go`, `task_merge_test.go`, `local_worktree.go`, `workspace.go`, `task_lock.go`, `dirlock.go`, `prompt.go`, `server/pkg/protocol/squad_brief.go`.
**Interface:** per-session source outcomes and immutable tips. Separate diff base from the tip delivered to the agent. Pending sources carry verified names/tips that the agent may merge after resolving conflicts.

- [x] Exercise finishing lock/timeout, ordered conflict, marker resolution, missing source, squad role, prerequisite and idempotence in temporary Git repositories. Run red.
- [x] Acquire/inspect/release one source at a time with bounded wait, skip self, use a nonblocking lock for a prerequisite that is also the parent, and skip cycle-closing waits, merge with --no-ff and hooks disabled. Preserve worktrees on error. Record pending outcomes by ancestry. Restrict manual Git to eligible sources in host mode. Run green and commit.

### Task 4 — Finish reporting and UI
**Files:** `server/pkg/protocol/bundle.go`, `server/internal/daemon/daemon.go`, `server/internal/service/run_finish.go`, `run_finish_test.go`, `server/pkg/db/queries/issue_activities.sql`, `server/pkg/db/generated/issue_activities.sql.go`, `packages/core/activities/schema.ts`, `packages/views/issues/timeline.tsx`, `packages/views/issues/build-timeline.ts`, `packages/views/issues/issue-page.test.tsx`, `packages/views/i18n/catalog/issues.ts`.
**Interface:** optional UnmergedSources on finish, one issue activity per finish transaction including run ID and identifiers.

- [x] Write a failing finish/retry activity test, implement reporting and catalog wording, verify and commit.

### Task 5 — Documentation and full gate
**Files:** `README.md`, `README.zh-CN.md`, `docs/architecture/design.md`, the approved design's status line.
- [x] Update user-facing branch and Ship behavior. Check both reserved ports and run the requested make check once at a time. Address failures, verify the final tree, and commit documentation.


## Verification entry points

- `server/internal/service/run_test.go` verifies relationship eligibility and ownership at claim time. `server/internal/service/task_integration_test.go` connects an authenticated child status change and the real parent claim to a Git worktree.
- `server/internal/daemon/task_merge_test.go` exercises queued receivers, source waits, cycles, replay conflicts, pinned manual merges, missing branches, three-source integration, fallback staging, squad roles and idempotence.
- `server/internal/daemon/local_worktree_test.go` and `ship_test.go` cover parent-origin delivery and a secret removed before a source was merged.
- `server/internal/service/run_finish_test.go` verifies an idempotent finish request. `packages/views/issues/issue-page.test.tsx` checks the localized count and identifiers in the rendered timeline.
