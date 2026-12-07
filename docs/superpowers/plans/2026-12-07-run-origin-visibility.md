# Run Origin Visibility Implementation Plan

**Goal** — Scope every run's read and agent-addressing visibility to the workspace member who started its run chain, while keeping a bound issue and its project reachable to the run working on it and leaving runs without an origin member unchanged.

**Architecture** — Store `origin_user_id` on `runs` when each run is queued (migration 111, with batched backfill from member triggers and `parent_run_id`, `retry_of_run_id`, `routed_from_run_id`). Resolve the origin member and their current workspace role when authenticating a run token (treating a departed origin member as having public-only access while keeping direct member-triggered token invalidation unchanged), and carry the bound issue's project ID on `RunPrincipal`. Update project, issue, document, search, run-read, agent-visibility, subscriber-management, peer-ask and completion-reviewer checks to read the origin member, while keeping personal app authorization and member inbox routes on their own rules.

**Spec** — `docs/superpowers/specs/2026-12-07-run-origin-visibility-design.md`, including all recommended choices in section 7.

### Task 1 — Migration 111 and batched backfill

- Write a failing migration test covering member-triggered runs, single-hop and multi-hop inheritance (`parent_run_id`, `retry_of_run_id`, `routed_from_run_id`), unlinked runs remaining null, and down/up round-trip.
- Add `111_run_origin_user.up.sql` and `111_run_origin_user.down.sql` with `runs.origin_user_id` and batched backfill, update `runs.sql` (`EnqueueRun`, `EnqueueFailoverRun`, `EnqueueContinuationRun`), and run `make sqlc`.

### Task 2 — Propagate `origin_user_id` across every run enqueue path

- Write failing service tests verifying `origin_user_id` on direct member runs, multi-hop chains (member → agent A → agent B → agent C), mentions, squad dispatch/parallel/synthesis/review/escalation, workflow handoff, retry/failover/continuation, member-created and run-created wakeups, peer ask and peer reply, parent `children_completed` synthesis, CI autofix, held dependency release, and runs with no origin member.
- Populate `origin_user_id` in `enqueueRun`, `EnqueueFailoverRun`, `EnqueueContinuationRun`, wakeup dispatch, peer ask resume, parent synthesis, CI autofix, and held dependency release.

### Task 3 — Origin-based visibility and bound-issue/project exemption

- Write failing service and handler tests covering:
  - 2-hop and 3-hop chains seeing private projects, issues, documents, search results and private/named agents iff the chain's origin member can see them, and owner-originated chains remaining unfiltered for projects and issues;
  - peer asks refusing private or `members`-visible target agents inaccessible to the chain's origin member;
  - bound issue and bound project remaining readable and writable after the origin member loses access to that private project, without exposing other private projects;
  - departed origin member restricting chained runs to public content plus their bound issue and project;
  - runs without an origin member keeping existing behaviour;
  - completion reviewer fallback using stored `origin_user_id` instead of walking the run chain at request time.
- Update `RunPrincipal`, `AuthenticateRunToken`, `RequireWorkspace`, `viewerProjectFilter`, `ensureProjectVisible`, `checkIssueVisible`, `ListProjects`, `ListIssues`, `ListRuns`/`RunService.Get`, `docViewer`, `agentRequester`, `viewerIsGuest`, `peer_ask`, `agent_issue_completion` (removing `resolveRunChainTriggerMember`), and handler originator helpers while keeping personal app consent and inbox access on direct-trigger rules.

### Task 4 — Documentation and verification

- Update `README.md`, `README.zh-CN.md`, and `docs/architecture/design.md`.
- Run Go tests (`-race`) for `migrations`, `service`, `handler`, `archtest`, and `cli` (`TestMessagesNameRealCommands`), plus lint rules.
