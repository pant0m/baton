# Task Integration Branch, Phase 1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every run on one issue works on a single shared task branch `baton/<issue>`, so a later agent sees the commits of every earlier agent on that issue.

**Architecture:** The server declares the branch model in the run bundle; everything else lives in the daemon. In the task model the worktree checks out the task branch directly, writable runs on the same issue queue behind a per-issue lock held from prepare to the end of ship, and parallel-review runs get a read-only detached snapshot. There is no merge at the end of a run.

**Tech Stack:** Go 1.27 (`server/internal/daemon`, `server/internal/service`, `server/pkg/protocol`), git ≥ 2.40 through the existing `localGit` runner, tests against real git repositories in temp dirs.

**Spec:** `docs/superpowers/specs/2026-12-02-task-integration-branch-design.md` (Chinese). This plan covers the spec's phase 1: §4.1 without the parent-branch start point, §4.2, §4.4 as far as it applies without parent branches, §4.5, §4.7, §4.8 and the branch-model declaration of §4.6. Sub-issue and prerequisite merging (§4.3) is phase 2 and gets its own plan.

## Global Constraints

- Read `AGENTS.md` first; its rules (lock order, no foreign keys, migrations append-only, i18n catalog, naming) are enforced by `make check`.
- The daemon enables the task model only when `bundle.BranchModel == protocol.BranchModelTask`. With the field absent, every code path must behave exactly as before this change; the existing tests are the proof and must pass unmodified unless a task below says otherwise.
- Task branch name: `baton/<issue identifier, lowercased and sanitised by sanitizeBranchSegment>`, e.g. `baton/bat-12`. Name collisions fall back to the existing `-<fingerprint>` suffix rule.
- Never lose a run's commits or the user's uncommitted edits. Never move a branch the user has checked out. Never push a commit that the secret scan has not covered.
- No new database table, no new run trigger kind, no migration in this phase.
- Lock order inside the daemon: task lock first, then the repository lock (`gitRootLockKey`). Never take the task lock while holding the repository lock.
- Work on the local branch `feat/task-integration-branch`. Commit after each task. Do not push, do not merge into `main`.
- Do not run real agent CLIs. Do not restart or reconfigure the services on ports 18180, 13100, 8090, 3001.
- Shell: the owner's zsh profile breaks `cd`; if it does, run commands as `/bin/bash --noprofile --norc -c 'cd "<repo>" && ...'`.

## Review Focus

1. A failed earlier run left its worktree preserved on disk with the task branch checked out. The next run on that issue must still start, and the preserved files must still be there (Task 3).
2. A parallel-review run starts on an issue that has no task branch yet and the agent writes files anyway. Nothing may be lost and no task branch may appear (Task 3).
3. The user checks out `baton/bat-12` in their own checkout while a run is queued. The run must fail with a clear reason and the branch must not move (Task 3).
4. An earlier run on the task branch committed a secret while auto-PR was off; auto-PR is switched on and a clean run finishes. The push must be blocked (Task 5).
5. A daemon with this change talks to a server that does not send `branch_model`. Branch names and behaviour must be exactly the old ones (Task 2).

---

## File Structure

| File | Responsibility in this change |
| --- | --- |
| `server/pkg/protocol/bundle.go` | `BranchModel` field and constant |
| `server/internal/service/run_claim.go` | set the field for issue runs |
| `server/internal/service/run_finish.go` | public message for the new failure code |
| `server/internal/daemon/local_worktree.go` | task branch planning, ownership record, read-only session, checked-out handling |
| `server/internal/daemon/task_lock.go` (new) | the per-issue lock key and acquire helper |
| `server/internal/daemon/workspace.go` | take and release the task lock around a worktree session |
| `server/internal/daemon/daemon.go` | whitelist the new failure code; skip delivery repair and ship for read-only runs |
| `server/internal/daemon/prompt.go` | task-model and read-only wording |
| `server/internal/daemon/ship.go` | scan range for task branches |
| `docs/architecture/design.md`, `README.md`, `README.zh-CN.md` | branch naming and queueing wording |

---

### Task 1: Server declares the branch model

**Files:**
- Modify: `server/pkg/protocol/bundle.go` (struct `RunExecutionBundle`, line ~63)
- Modify: `server/internal/service/run_claim.go` (bundle construction, line ~406)
- Test: the existing service test file that covers run claiming (find it with `grep -ln "RunExecutionBundle\|ClaimRun" server/internal/service/*_test.go`)

**Interfaces:**
- Produces: `protocol.BranchModelTask = "task"`; `RunExecutionBundle.BranchModel string` with tag `json:"branch_model,omitempty"`.

- [ ] **Step 1: Write the failing tests** `TestClaimedIssueRunDeclaresTaskBranchModel` (a claimed issue-scope run has `bundle.BranchModel == "task"`) and `TestClaimedChatRunDeclaresNoBranchModel` (a chat-scope run has `bundle.BranchModel == ""`).
- [ ] **Step 2: Run them, expect FAIL** (`cd server && go test ./internal/service -run 'TestClaimed(Issue|Chat)RunDeclares' -count=1`).
- [ ] **Step 3: Add the constant and field; set `BranchModel: protocol.BranchModelTask` when `Run.Scope` is the issue scope.**
- [ ] **Step 4: Run the tests, expect PASS; run `go test ./pkg/protocol ./internal/service -count=1`.**
- [ ] **Step 5: Commit** `feat(protocol): declare the task branch model in run bundles`.

---

### Task 2: Plan the task branch in the daemon

**Files:**
- Modify: `server/internal/daemon/local_worktree.go` (`worktreeOwner`, `localBranchPlan`, `resolveLocalBranchPlan`, `planConversationBranch`, `readVerifiedBranchRecord`, `recordState`)
- Test: `server/internal/daemon/local_worktree_test.go`

**Interfaces:**
- Consumes: `bundle.BranchModel`, `protocol.BranchModelTask`.
- Produces: `localBranchPlan.taskModel bool`; `localWorktreeSession.taskModel bool`; a task-model `worktreeOwner` has `AgentID == ""` and is valid when `WorkspaceID` and `IssueID` are set.

Decisions:
- In the task model the owner is `{WorkspaceID, IssueID}`. `valid()` accepts an empty `AgentID` only for a task-model owner; the legacy model keeps requiring all three.
- The state commit under `refs/baton/local-state/<branch>` omits the `Baton-Agent` trailer for a task-model owner. A record that carries a `Baton-Agent` trailer never verifies as a task-model owner, and the reverse, so a legacy branch is never continued as a task branch.
- Continue rule is unchanged: branch exists and its record verifies → continue from its tip; branch is an ancestor of `HEAD` → reset to `HEAD` (a fast-forward); branch exists but is not owned → try the `-<fingerprint>` name, then the per-run fallback name.
- Replay of the user's uncommitted edits, leftovers and state refs keep their current behaviour, keyed by the task branch name.

- [ ] **Step 1: Write the failing tests**

| Test | Asserts |
| --- | --- |
| `TestTaskBranchSharedAcrossAgents` | agent A commits `a.txt` on issue BAT-7 and finalizes; agent B prepares on BAT-7: `session.branch == "baton/bat-7"`, `session.continued`, `a.txt` exists in B's worktree |
| `TestTaskBranchNameIgnoresAgentName` | two different agent names produce the same branch name for one issue |
| `TestLegacyBranchWhenModelUnset` | same bundle without `BranchModel` → `baton/<agent>/bat-7`, exactly as today |
| `TestTaskBranchFastForwardsAfterUserMerge` | user merges `baton/bat-7` into `HEAD` and adds a commit; next run starts from that `HEAD` commit |
| `TestTaskBranchDoesNotAdoptLegacyOrForeignBranch` | a pre-existing branch named `baton/bat-7` without a task-model record is left untouched; the run uses `baton/bat-7-<fingerprint>` |

- [ ] **Step 2: Run, expect FAIL** (`go test ./internal/daemon -run 'TestTaskBranch|TestLegacyBranchWhenModelUnset' -count=1`).
- [ ] **Step 3: Implement the planning and record changes.**
- [ ] **Step 4: Run the new tests and the whole package** (`go test ./internal/daemon -count=1`), expect PASS with no existing test edited.
- [ ] **Step 5: Commit** `feat(daemon): one task branch per issue when the server declares the task model`.

---

### Task 3: Queue writable runs per issue, read-only review runs, checked-out branches

**Files:**
- Create: `server/internal/daemon/task_lock.go`
- Modify: `server/internal/daemon/workspace.go` (`prepareLocalWorkspace`), `server/internal/daemon/local_worktree.go` (`prepareLocalWorktreeSession`, `addLocalWorktreeForPlan`, `finalize`, `checkDelivery`, `discard`), `server/internal/daemon/daemon.go` (`safePreparationFailureCode`), `server/internal/service/run_finish.go` (failure message table, both switch and the list at line ~100, and `dashboard.go:138` if it enumerates the same constants)
- Test: `server/internal/daemon/local_worktree_test.go`, `server/internal/daemon/directory_wait_test.go`

**Interfaces:**
- Consumes: `localBranchPlan.taskModel` from Task 2; `bundle.Run.TriggerKind`.
- Produces:
  - `func taskLockKey(gitRootLockKey, issueID string) string`
  - `localWorktreeSession.readOnly bool`
  - `localWorktreeSession.releaseTaskLock func()` (non-nil only when the session holds the lock)
  - failure code `"worktree_branch_checked_out"`

Decisions:
- **Writable run** (task model, trigger kind is not `squad_parallel`): acquire the task lock with the context it was given (so the existing directory-wait reporting shows the run as waiting), then prepare as today. The lock is released by the `release` func that `prepareWorkspace` returns, which `execute` defers until after finalize, ship and diff capture. Every error path after acquisition releases it.
- **Read-only run** (task model and `bundle.Run.TriggerKind == "squad_parallel"`): no task lock. `git worktree add --detach` at the task branch tip, or at `HEAD` when the task branch does not exist yet. No replay of local edits, no baseline commit, no state record. `checkDelivery` returns nil. `finalize` never moves a branch: if the worktree is dirty or `HEAD` moved, save everything as one leftover commit whose parent is the start commit; `outcome.Branch` is the task branch name when it exists, otherwise empty. The leftover must survive `pruneOrphanedLocalRefs`, including when the task branch does not exist; pick the mechanism and pin it with the test below.
- **Task branch checked out elsewhere**: in the task model `addLocalWorktreeForPlan` does not fall back to another branch name.
  - Held by a worktree under this daemon's own `<DataDir>/worktrees/` (a preserved worktree of an earlier run): detach that worktree in place with `git -C <path> update-ref --no-deref HEAD <tip>`, which leaves its files and index alone, then add the new worktree.
  - Held by anything else: return `&PreparationError{"worktree_branch_checked_out", "task branch <name> is checked out in <path>; switch that checkout to another branch and retry"}`.
- Public message in `run_finish.go`: `runWorktreeBranchCheckedOut = "run failed (the task branch is checked out elsewhere; switch that checkout to another branch and retry)"`.

- [ ] **Step 1: Write the failing tests**

| Test | Asserts |
| --- | --- |
| `TestTaskRunsOnSameIssueQueue` | session A is prepared; preparing B on the same issue blocks; after A finalizes and its release runs, B proceeds and sees A's commit |
| `TestTaskRunsOnDifferentIssuesDoNotQueue` | B on another issue prepares while A is held |
| `TestTaskLockReleasedWhenPreparationFails` | a preparation error after the lock was taken leaves the lock free for the next run |
| `TestParallelReviewRunIsReadOnly` | with A held, a `squad_parallel` run prepares at once on a detached `HEAD` equal to the task tip; after it writes a file and finalizes, the task branch tip is unchanged and the file is recoverable from the reported leftover ref |
| `TestParallelReviewRunWithoutTaskBranch` | no task branch exists; the run writes a file; after finalize no `baton/bat-7` branch exists, the leftover ref exists, and it still exists after another run prepares on the same repository (prune ran) |
| `TestTaskBranchCheckedOutByUserFails` | user checks out `baton/bat-7` in the source checkout; prepare returns a `PreparationError` with kind `worktree_branch_checked_out`; branch tip unchanged; lock free afterwards |
| `TestTaskBranchHeldByPreservedRunWorktree` | an earlier run failed with unresolved conflicts and kept its worktree; the next run prepares on `baton/bat-7`; the preserved directory still has its files |
| `TestSafePreparationFailureCodeAllowsBranchCheckedOut` | `safePreparationFailureCode("worktree_branch_checked_out")` returns the code |

- [ ] **Step 2: Run, expect FAIL.**
- [ ] **Step 3: Implement `task_lock.go` and the session changes.**
- [ ] **Step 4: Add the failure message on the server with a table test next to the existing ones for `worktree_unresolved_conflict`.**
- [ ] **Step 5: Run `go test ./internal/daemon ./internal/service -count=1 -race`, expect PASS.**
- [ ] **Step 6: Commit** `feat(daemon): queue writable runs per issue and give review runs a read-only snapshot`.

---

### Task 4: Tell the agent what branch it is on

**Files:**
- Modify: `server/internal/daemon/prompt.go` (`writeWorktreeSections`)
- Test: `server/internal/daemon/prompt_test.go`

**Interfaces:**
- Consumes: `localWorktreeSession.taskModel`, `.readOnly`, `.branch`, `.baseCommit`.

Exact copy for the task model (replaces the first sentence of `## Task Branch & Delivery Rules`; the bullet rules below it stay):

> You are working in an isolated git worktree on the task branch `<branch>`, starting from commit `<base>`. Every run on this issue uses this branch, so commits made earlier by you or by your teammates are already in this worktree.

Exact copy for a read-only run (replaces the whole section):

> ## Read-Only Snapshot
> This worktree is a read-only snapshot of this issue's code at commit `<base>`. Do not commit, and do not rely on file changes: nothing you change here is delivered. Post your findings as a comment on the issue.

- [ ] **Step 1: Write the failing tests** `TestPromptDescribesSharedTaskBranch` (contains "Every run on this issue uses this branch"), `TestPromptForReadOnlySnapshot` (contains "## Read-Only Snapshot", does not contain "Task Branch & Delivery Rules"), `TestPromptLegacyBranchWordingUnchanged` (legacy session output is byte-identical to today's; capture today's output first).
- [ ] **Step 2: Run, expect FAIL.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run `go test ./internal/daemon -run TestPrompt -count=1`, expect PASS.**
- [ ] **Step 5: Commit** `feat(daemon): describe the shared task branch and read-only snapshots to agents`.

---

### Task 5: Baton Ship scans everything it pushes

**Files:**
- Modify: `server/internal/daemon/ship.go` (`shipCompletedRun`, new helper), `server/internal/daemon/daemon.go` only if needed to pass session flags
- Test: `server/internal/daemon/ship_test.go`

**Interfaces:**
- Consumes: `localWorktreeSession.taskModel`, `.readOnly`.
- Produces: `func shipScanBase(ctx context.Context, runner gitRunner, repoDir, branch string, res protocol.ProjectResourceSnapshot) (string, error)`.

Decisions:
- A read-only run never ships.
- For a task-model session the scan range is `shipScanBase(...)..branch` instead of `wt.baseCommit..branch`. `shipScanBase` returns `git merge-base <branch> <base ref>`, where the base ref is the first that resolves of `refs/remotes/origin/<res.BaseBranch>`, `refs/heads/<res.BaseBranch>`, the target of `refs/remotes/origin/HEAD`. When `res.BaseBranch` is empty, start from `refs/remotes/origin/HEAD`.
- When no base ref resolves, `shipScanBase` returns an error and the push is skipped with a logged warning, the same way a failed diff scan is handled today. The run stays completed.
- Legacy sessions keep the current range.

- [ ] **Step 1: Write the failing tests** `TestShipScansEarlierRunsOnTaskBranch` (run 1 commits a line containing a `ghp_` token with auto-PR off; run 2 commits a clean file with auto-PR on → outcome `failed`, failure code `ship_secret_detected`, nothing pushed to the test remote), `TestShipSkipsPushWhenScanBaseUnresolvable` (no `origin/HEAD`, no base branch → no push, outcome still `completed`), `TestShipSkippedForReadOnlyRun`, `TestShipLegacyScanRangeUnchanged`.
- [ ] **Step 2: Run, expect FAIL.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run `go test ./internal/daemon -run TestShip -count=1`, expect PASS.**
- [ ] **Step 5: Commit** `fix(daemon): scan every unpushed commit before shipping a task branch`.

---

### Task 6: Documentation and full gate

**Files:**
- Modify: `docs/architecture/design.md` (lines ~169 and ~191), `README.md` (line ~47), `README.zh-CN.md` (lines ~217 and ~224)
- Modify: `docs/superpowers/specs/2026-12-02-task-integration-branch-design.md` (status line → 已确认，第一期已实现)

- [ ] **Step 1: Update the documents**: the branch is `baton/<任务编号>` shared by every run on the issue; writable runs on one issue queue; parallel-review runs are read-only; the old per-agent naming applies only when an older server is connected.
- [ ] **Step 2: Check the web UI needs no change.** The run detail already shows the branch name, the directory-wait state and the failure message from the server. Open `packages/views/runs` and confirm the three render for a task-model run; if a string is missing, add it to `packages/views/i18n/catalog/` with a unit test. Say in the report what you found.
- [ ] **Step 3: Run the full gate once**: `env -u NO_COLOR BATON_E2E_SERVER_PORT=28119 BATON_E2E_WEB_PORT=23039 make check`. Before starting, `lsof -nP -iTCP:28119 -iTCP:23039 -sTCP:LISTEN` must be empty; never run two e2e runs at once. Expect every stage to pass. If an existing test fails, find out whether this change caused it before touching the test.
- [ ] **Step 4: Commit** `docs: describe the shared task branch`.
