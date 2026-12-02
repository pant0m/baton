# Delivery Acceptance Loop Implementation Plan

**Goal:** Request a result owner's acceptance when an agent delivers, preserve the reviewed version, and connect approval to code delivery.

**Architecture:** Resolve eligibility in the issue service using workspace-scoped reads. Reuse review rounds, assignment, return and inbox. Freeze cumulative Git evidence per run. Claim PR approval in a short transaction, invoke an authenticated daemon, then finalize conditionally. Drive merge completion from linked PR state.

**Tech stack:** Go, sqlc, PostgreSQL, Git, Zod and React.

**Spec:** `docs/superpowers/specs/2026-12-02-delivery-acceptance-loop-design.md` §§4–7.

## Global Constraints

Follow AGENTS.md, preserve fixed handlers and optional protocol fields, append migrations without foreign keys. Use unlocked reviewer reads. No writes to the user's checkout, index or refs during acceptance. Credentials exist only in existing storage and the authenticated daemon request. Local commits only. Use fake HTTP and disposable databases.

## Review Focus

Check every status-write entry point, projectless delivery, member departure, stale decisions, merge webhook replay, snapshots after redelivery and offline approval. Preserve legacy workflow behavior and per-run diffs.

## File Structure and Tasks

### Task 1 — Eligibility, assignment and delivery instructions
**Files:** `server/internal/service/{actor,autopilot,issue,issue_move,issue_review,run_claim,run_token,delivery_acceptance_test}.go`, `server/internal/handler/{issues,ux_chief_of_staff_test}.go`, `server/pkg/protocol/{bundle,squad_brief}.go`, `server/internal/daemon/prompt.go`.
**Interface:** optional delivery status, reviewer derived from owner/creator, source-run-linked round.
- [x] Test human moves, agent completion, delegated children, chat ownership, schedule exemption, notification and projectless return first. Run red. Implement, run green and commit.

### Task 2 — Review lifetime and membership
**Files:** `server/internal/service/{issue_review,member,delivery_acceptance_test}.go`, `server/pkg/db/queries/issue_reviews.sql`, `server/migrations/056_delivery_acceptance.{up,down}.sql`, `server/pkg/db/generated/{issue_reviews.sql,models}.go`.
**Interface:** distinguish automatic rounds and their processing state. Resolve replacement reviewer under workspace serialization.
- [x] Test reviewer departure, admin decisions and repeated summary with a fresh run first. Implement and commit.

### Task 3 — Cumulative evidence
**Files:** `server/internal/daemon/{local_worktree,diff_capture,diff_capture_test}.go`, `server/internal/service/{run_diff,issue_review_diff,task_integration_test}.go`, `server/pkg/protocol/bundle.go`, `server/migrations/057_cumulative_run_diff.{up,down}.sql`, `server/pkg/db/queries/run_diffs.sql`, `server/pkg/db/generated/{run_diffs.sql,models}.go`.
**Interface:** optional cumulative diff and local merge metadata keyed by source run. Keep legacy run diff as fallback.
- [x] Test two runs and byte/ref stability in a disposable Git repo first. Implement, verify and commit.

### Task 4 — PR readiness and decision coordination
**Files:** `server/internal/daemon/{pr_ready,rpc,ship_test}.go`, `server/pkg/protocol/rpc.go`, `server/internal/service/{delivery_pr,issue_review,issue_move,vcs_pr,delivery_acceptance_test}.go`, `server/internal/handler/{handler,issue_reviews,issues}.go`, `server/pkg/db/queries/issue_pull_requests.sql`, `server/pkg/db/generated/issue_pull_requests.sql.go`.
**Interface:** authenticated PR-ready RPC, approve-only option, atomic claim and conditional finalization, all-linked-PR merge transition.
- [x] Exercise concurrent decisions, reply loss/retry, offline, early and multiple merges with fake hosts first. Implement, verify and commit.

### Task 5 — Reviewer interface and documentation
**Files:** `packages/core/{api/endpoints/work-items,activities/schema,issues/reviews-schema,reviews/schema,realtime/sync}.ts`, `packages/views/issues/{issue-reviews,issue-sidebar,issues-page,issues-page.test,my-reviews-page,review-diff-panel,review-diff-panel.test,timeline,use-delivery-move-confirmation}.tsx`, `packages/views/{i18n/catalog/issues,shared/error-message}.ts`, `docs/architecture/design.md`.
**Interface:** show round evidence, delivery effects, waiting status, merge command, retry/approve-only and movement confirmation. List includes submitter and diff counts.
- [x] Test controls and history first. Implement, document, run focused tests and commit.

### Task 6 — Full verification
- [x] Verified ports 28119 and 23039 were free. Ran one end-to-end suite at a time against disposable PostgreSQL 17. Final `make check` exited 0. Go race tests passed in 36 packages (17 had no tests), typecheck and lint passed in all five packages, 2,308 frontend and tooling tests passed, both production builds passed, and Playwright passed 87/87 with one worker.

The gate caught a stale-run error taking the wrong precedence and a board filter assertion that still expected the delivering agent to be the assignee. Both were corrected. The final gate used a temporary database server after the shared local test PostgreSQL entered recovery.

## Verification entry points

- `server/internal/service/delivery_acceptance_test.go` covers human and run moves, scheduled creation, projectless return, redelivery history, concurrent decisions, PR merge events and reviewer departure. `server/internal/service/task_integration_test.go` compares every file in a dirty local repository, including its Git index and refs, before and after acceptance.
- `server/internal/handler/ux_chief_of_staff_test.go` follows a chat-created issue through worker delivery into the requesting member's inbox. Existing handler and review tests cover delegated children and fixed review steps.
- `server/internal/daemon/diff_capture_test.go` captures two commits while preserving unrelated staged and unstaged changes. `server/internal/daemon/ship_test.go` uses local fake GitHub and GitLab endpoints to exercise retries and credential handling.
- `packages/views/issues/issues-page.test.tsx` checks forward and backward moves from the board and issue sidebar. `packages/views/issues/review-diff-panel.test.tsx` checks the local merge command. `e2e/agents-and-runs.spec.ts` follows a delivery from the daemon into the member's review queue and verifies the assignee filter in board and list views.
