# Delivery Acceptance Loop Implementation Plan

**Goal:** Request a result owner's acceptance when an agent delivers, preserve the reviewed version, and connect approval to code delivery.

**Architecture:** Resolve eligibility in the issue service using workspace-scoped reads. Reuse review rounds, assignment, return and inbox. Freeze cumulative Git evidence per run. Claim PR approval in a short transaction, invoke an authenticated daemon, then finalize conditionally. Drive merge completion from linked PR state.

**Spec:** docs/superpowers/specs/2026-12-02-delivery-acceptance-loop-design.md §§4–7.

## Global Constraints

Follow AGENTS.md, preserve fixed handlers and optional protocol fields, append migrations without foreign keys. Use unlocked reviewer reads. No writes to the user's checkout, index or refs during acceptance. Credentials exist only in existing storage and the authenticated daemon request. Local commits only. Use fake HTTP and disposable databases.

## Review Focus

Check every status-write entry point, projectless delivery, member departure, stale decisions, merge webhook replay, snapshots after redelivery and offline approval. Preserve legacy workflow behavior and per-run diffs.

## File Structure and Tasks

### Task 1 — Eligibility, assignment and delivery instructions
**Files:** server/internal/service/{issue,issue_move,issue_review,run_claim}.go, server/pkg/protocol/{bundle,squad_brief}.go, server/internal/daemon/prompt.go, server/internal/service/delivery_acceptance_test.go.
**Interface:** optional delivery status, reviewer derived from owner/creator, source-run-linked round.
- [ ] Test human moves, agent completion, delegated children, chat ownership, schedule exemption, notification and projectless return first. Run red. Implement, run green and commit.

### Task 2 — Review lifetime and membership
**Files:** server/internal/service/{issue_review,member}.go, server/pkg/db/queries/issue_reviews.sql, server/migrations/056_delivery_acceptance.{up,down}.sql, generated sqlc files, server/internal/service/delivery_acceptance_test.go.
**Interface:** distinguish automatic rounds and their processing state. Resolve replacement reviewer under workspace serialization.
- [ ] Test reviewer departure, admin decisions and repeated summary with a fresh run first. Implement and commit.

### Task 3 — Cumulative evidence
**Files:** server/internal/daemon/{local_worktree,daemon}.go, server/internal/service/{run_diff,issue_review_diff}.go, server/pkg/db/queries/run_diffs.sql, server/pkg/protocol/bundle.go, server/internal/daemon/local_worktree_test.go.
**Interface:** optional cumulative diff and local merge metadata keyed by source run. Keep legacy run diff as fallback.
- [ ] Test two runs and byte/ref stability in a disposable Git repo first. Implement, verify and commit.

### Task 4 — PR readiness and decision coordination
**Files:** server/internal/daemon/{rpc,ship,ship_test}.go, server/pkg/protocol/rpc.go, server/internal/service/{daemon_rpc,issue_review,issue_move,vcs_pr}.go, server/internal/handler/issue_reviews.go, server/internal/service/delivery_acceptance_test.go.
**Interface:** authenticated PR-ready RPC, approve-only option, atomic claim and conditional finalization, all-linked-PR merge transition.
- [ ] Exercise concurrent decisions, reply loss/retry, offline, early and multiple merges with fake hosts first. Implement, verify and commit.

### Task 5 — Reviewer interface and documentation
**Files:** packages/core/reviews/{schema,queries,mutations}.ts, packages/views/issues/{issue-reviews,my-reviews-page,review-diff-panel}.tsx, packages/views/i18n/catalog/issues.ts, packages/views/issues/my-reviews-page.test.tsx, docs/architecture/design.md.
**Interface:** show round evidence, delivery effects, waiting status, merge command, retry/approve-only and movement confirmation. List includes submitter and diff counts.
- [ ] Test controls and history first. Implement, document, run focused tests and commit.

### Task 6 — Full verification
- [ ] Verify ports 28119/23039 are free, run a single make check with requested environment, fix regressions, record test counts and commit any fixes.
