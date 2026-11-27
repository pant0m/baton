# Plan 4 (v2): Collaboration, Squads, Live Steering (Pi RPC) & Direct Chat

> **Scope**: Final v1 milestone for **接力（Baton）**, implementing Design Doc §§4.1, 4.3, 4.5, 4.6, 4.7, 5.5 on top of Plan 3 (`main @ badb779`, migrations `001`–`022`).
> **Clean-room rule**: Implementers read only this plan, `AGENTS.md`, `docs/superpowers/specs/2026-11-26-agent-collab-platform-design.md`, and `.superpowers/sdd/plan-4-reference-digest.md`. Never copy code, SQL, prompts, copy, or assets from external reference repos, and never mention the reference project name in code, commits, or docs.
> **Explicit Exclusions (§6)**: No comment reactions, no resolve-comment state, no pre-send trigger preview, no scheduled autopilot tasks, no global inbox, no analytics dashboards.
> **Revision History**: v2 resolves all 13 Blocking (`B1–B13`), 10 Important (`I1–I10`), and 2 Minor (`M1–M2`) findings from `.superpowers/sdd/plan-4-review-astra.md`.

---

## 1. Architectural Rulings

### 1.1 Global Lock Order Extension (`AGENTS.md` §锁的顺序)

Every multi-table transaction acquires row locks in strictly increasing order:

```
workspaces (1)
  → issue_statuses (2, key asc)
  → workflows (3, id asc)
  → projects (4, id asc)
  → issues (5a, id asc) / chats (5b, id asc)
  → comments (6, root, replies id asc)
  → attachments (7, id asc)
  → runtimes (8, id asc)
  → squads (9a, id asc)
  → agents (9b, id asc)
  → skills (10a, id asc) / mcp_servers (10b, id asc)
  → runs (11, id asc)
  → run_inputs (12, id asc)
```

Strict phased-locking invariants (resolving `B5`, `B6`, `B8`, `B11`, `B12`, `B13`):
- **`issues (5a)` and `chats (5b)` are strictly disjoint**: every `runs` and `run_tokens` row binds to **either** `issue_id` **or** `chat_id` (enforced by DB `CHECK`).
- **`squads (9a)` strictly precedes `agents (9b)`**: any transaction validating a squad and locking its leader/members locks all involved `squads (9a, id asc)` first, then the union of all involved `agents (9b, id asc)`.
- **`Agent.Archive`** holds ONLY `agents (9b) → runs (11, id asc) → run_inputs (12, id asc)`. It cancels unfinished issue and chat runs, revokes tokens, and marks pending `run_inputs` as `failed` (`failure_reason = 'agent_archived'`) WITHOUT reacquiring `issues`, `chats`, or `squads` and WITHOUT scheduling chat fallback or squad leader failure escalation (explicit ruling: archiving a member cancels its work rather than escalating an expected administrative archive to the leader).
- **`Squad.Archive`** holds `workspaces (1) → workflows (3, id asc) → issues (5a, id asc) → squads (9a) → agents (9b) → runs (11, id asc)` to atomically transfer issues and workflow steps and fence queued squad runs in one transaction.
- **`Issue.Update` entering or leaving squad ownership** MUST acquire `workspaces (1)` first (retrying under `workspaces (1)` just like `errIssuePlacementChanged` when `in.Assignee.Type == "squad"` OR locked `before.AssigneeType == "squad"`), closing the `Squad.Archive` enumeration race (`B12`).
- **`Issue.Update` attachment ordering (`B6`)**: bind description attachments (`7`) BEFORE locking `squads (9a)` / `agents (9b)`.
- **`Workflow.Create / Update` (`B6`)**: perform squad (`9a, id asc`) and agent (`9b, id asc`) validation/locking AFTER `prepareSteps` (`2`) and AFTER any project/issue remaps (`4 → 5a`), in the late handler-lock phase.
- **`Comment.Create` phased locking (`B5`, `B6`, `B7`)**:
  1. Lock `issues (5a)` with **`FOR UPDATE`** (`LockIssueForWrite`), then use the freshly locked `status_key`, `assignee_type`, `assignee_id`, `project_id`.
  2. Lock thread root/reply `comments (6)` (`FOR UPDATE`) and bind `attachments (7)`.
  3. Determine all involved squad IDs (explicit `@squad`, issue squad owner, thread guest squad context) and lock ALL involved `squads (9a, id asc)` (`FOR SHARE`).
  4. Determine the union of ALL involved agent IDs (mentioned agents, squad leaders, squad peers, thread reply agent, issue assignee agent) and lock ALL involved `agents (9b, id asc)` (`FOR UPDATE` for recipient agents that will mutate queue/run state — conflicting with `Run.Claim` — or `FOR SHARE` for read-only checks; to avoid lock upgrades, lock recipient `agents (9b, id asc)` `FOR UPDATE` in sorted UUID order!).
  5. Query and lock the union of ALL relevant `runs (11, id asc)`: the caller's source run-token run (if any), every active (`claimed`/`running`) run on `(ws, issue, recipient)`, and every `queued` run on `(ws, issue, recipient)`. Recheck the caller's run token under its acquired run lock (`fenceRunWrite` reuses the held lock!).
  6. Lock/insert/update `run_inputs (12, id asc)` and enqueue/cancel/coalesce using already-locked rows.
- **`Run.Claim` (`B13`)**: locks `runtimes (8) → agents (9b) → runs (11, id asc)`. Never locks `issues`, `chats`, or `squads` during claim. Instead, `Squad.Archive` and `Squad.Update` fence affected queued squad runs (see §1.4 & §1.8), and `loadExecutionBundle` rechecks active squad/member eligibility under `RepeatableRead`.
- **`Run.StartRun`, `Run.HeartbeatRun`, `Run.AppendEvents`, `Run.ReportUsage`, `Run.PutSession`**: lock `runtimes (8) → runs (11)`.
- **`Run.AckRunInput` (`B8`)**: separate scope-aware entry points! Discover immutable `(issue_id, chat_id)` from `runs` without locking; if `chat_id != NULL` and `status == 'failed'` (may schedule fallback), lock **`chats (5b) → runtimes (8) → agents (9b) → runs (11, id asc) → run_inputs (12, id asc)`** and revalidate; otherwise lock **`runtimes (8) → runs (11) → run_inputs (12)`**.
- **`Run.FinishRun` & `RunSweeper` (`B8`)**: share ONE scope-aware finalizer:
  - **Issue run**: `workspaces (1) → issue_statuses (2, 'todo') → issues (5a, including potential todo rebalance column, id asc) → runtimes (8) → squads (9a, if run has squad_id) → agents (9b, union of failed agent + squad leader, id asc) → runs (11, id asc) → run_inputs (12, id asc)`.
  - **Chat run**: `chats (5b) → runtimes (8) → agents (9b) → runs (11, id asc) → run_inputs (12, id asc)`.
- **`Chat.Send / Stop / Archive / Restore / Delete`**: lock `chats (5b) → agents (9b, if sending) → runs (11, id asc) → run_inputs (12, id asc)`.

### 1.2 Private Chat Privacy & Executor Trust Boundary (`B1`, `B2`, `B3`, `B4`, `I4`)

- **Explicit Trust Decision (`B2`)**:
  - **Server-side transcript & realtime privacy**: Private chats are strictly isolated per `(workspace_id, owner_user_id)`. Other workspace members — including workspace `owner` and `admin` — CANNOT list, read, message, steer, stop, archive, or delete another user's private chat (`404` on single-resource routes), and receive **zero** WebSocket events for it.
  - **Executor trust boundary (disclosed to creator)**: In self-hosted/team workspaces, an agent may be bound to a runtime operated by another workspace member (e.g., an admin's shared Mac mini). Because `Run.Claim` delivers plaintext prompts to the agent's bound runtime, the **configured runtime operator is a trusted executor** for that agent. The UI explicitly displays the agent's bound runtime machine name & owner in the new-chat picker and chat header (e.g., `"在 <机器名>（<所有者>）上执行"`). The daemon isolates each chat into `<DataDir>/chats/<chat_id>` by convention within the executor OS account.
  - *(Note: If the user later prefers restricting direct chat strictly to creator-owned runtimes, a single workspace policy check in `ChatService` can gate it without schema changes.)*
- **Strict API Scope Separation (`B1`)**:
  - Generic workspace run routes (`GET /api/runs`, `GET /api/runs/{id}`, `GET /api/runs/{id}/events`, `POST /api/runs/{id}/cancel`, `POST /api/runs/{id}/inputs/{input_id}/fallback`, `GET /api/issues/{issue}/runs`) are **strictly issue-scoped (`issue_id IS NOT NULL`)**. The predicate `issue_id IS NOT NULL` is enforced in SQL **before** cursor pagination and inside cancel/fallback transactions. Passing a chat run ID to any generic `/api/runs/*` route returns **`404 Not Found`** (even for the chat owner — owners always interact with chat runs through `/api/chats/{id}/runs/*` so stop/draft recovery is never bypassed!).
  - Owner-scoped chat run routes (`/api/chats/{id}/runs/{run_id}/events`, `/api/chats/{id}/runs/{run_id}/stop`) verify `(workspace_id, owner_user_id, chat_id, run_id)` together in SQL.
  - Internal daemon/sweeper lookups use an internal `getRunScope` helper that accepts both issue and chat runs.
- **Audience-Aware Realtime Publisher (`B3`)**:
  - Every run/event/input mutation resolves its **audience** (`nil` for workspace-wide issue runs; `&chat.OwnerUserID` for private chat runs) inside the transaction **before commit/deletion** and passes it into `publishRun(actor, audience, row)`, `publishRunEvent(actor, audience, ev)`, and `publishRunInput(actor, audience, inp)`.
  - Applies uniformly across: `enqueue`, `Claim`, `requeueUndeliveredRun`, `StartRun`, `IngestEvents`, `ReportUsage`, `AckRunInput`, `FinishRun`, `RunSweeper`, `CancelRun`, `Agent.Archive`, `Chat.Delete`, and `Chat.Stop`.
  - Defensive guard: if `row.ChatID.Valid` and `audience == nil`, **suppress the broadcast** and log a warning (fail-closed privacy!).
- **Run-Token Scope & Guest Authority (`B4`)**:
  - `run_tokens` binds `(workspace_id, run_id, agent_id, scope ('issue'|'chat'), issue_id, chat_id)` and authentication re-verifies against the `runs` row.
  - **Chat run tokens (`scope == 'chat'`)**:
    - Rejected with **`403 ErrRunForbidden`** at ALL actor write endpoints (`POST /api/issues`, `POST /api/issues/{issue}/move`, `POST /api/issues/{issue}/comments`) BEFORE input parsing and in `fenceRunWrite`.
    - **Allowed read-only GET allowlist** for chat run tokens: `GET /api/members`, `GET /api/agents` (reduced projection), `GET /api/agents/{id}`, `GET /api/squads`, `GET /api/squads/{id}`, `GET /api/statuses`, `GET /api/workflows`, `GET /api/workflows/{id}`, `GET /api/projects`, `GET /api/projects/{id}`, `GET /api/issues`, `GET /api/issues/{issue}`, `GET /api/issues/{issue}/children`, `GET /api/issues/{issue}/comments`, `GET /api/issues/{issue}/activities`, `GET /api/issues/{issue}/attachments`.
    - `baton-tools.ts` checks `BATON_RUN_SCOPE=chat` and registers ONLY `baton_issue_get` and `baton_issue_list`.
  - **Guest squad issue runs (`runs.is_guest == true`)**:
    - Persisted on `runs` at enqueue time whenever a squad is triggered as a guest (via `@squad` on an issue NOT owned by that squad, or member dispatch descending from a guest squad thread).
    - `Issue.Move` rejects any run token whose locked `runs.is_guest == true` with **`403 ErrRunForbidden`** (Digest: "Ownership and authority over the issue's status stay with its owner").
- **Complete Deletion Cleanup (`I4`)**:
  - `Chat.Delete` holds `chats (5b) → runs (11, id asc) → run_inputs (12, id asc)`: collects active `(run_id, runtime_id)` cancel targets and `owner_user_id` audience, revokes all `run_tokens`, deletes `run_inputs`, `run_events`, `run_usage`, `runs`, `chat_messages`, `agent_chat_sessions`, and `chats` in one transaction. Post-commit notifies daemon `CancelRun` and publishes `chat:deleted` (audience = `owner_user_id`). Any late daemon HTTP call returns `404/409` and cannot recreate rows.
  - Daemon sweeps local `<DataDir>/chats/<chat_id>` workdirs whose mtime is older than 7 days and not active on startup.
  - `Issue.Delete` deletes `squad_handoffs` and `run_inputs` referencing deleted issue comments alongside `comments → attachments → runs → pins`.

### 1.3 Workflow Auto-Handoff & Autonomous Move Guard (`I3`)

- **Single scheduling cause**: `Issue.Create`, `Issue.Update`, and `Issue.Move` call ONE unified `resolveIssueRunTrigger(...)` evaluating destination step + explicit assignee once (at most 1 run enqueued).
- **Entry & backlog rules**:
  - Entering a new step in the same project (create or status change, assignee omitted) applies the step's eligible handler (`member`, active `agent`, or active `squad` with active leader).
  - Explicit `assignee` in the same request (including clear to `null`) overrides step handoff.
  - No-op status save, reorder, field edit, cross-project move, workflow switch, step removal remap, and editing step handler/instructions on an occupied column trigger zero runs.
  - `backlog`, `done`, and `cancelled` steps require `handler_type = 'none'`. Built-in `in_review` has `none` in the Default workflow (stopping automation for human review), while custom workflows may assign a reviewer handler (member, agent, or squad) to `in_review`.
  - `backlog` never triggers any run (including `@` mentions). Moving directly from `backlog` to `category IN ('done', 'closed')` never triggers a run.
  - Run completion never auto-moves an issue. Failure rollback to `todo` is bookkeeping and never triggers the `todo` step handler.
- **Run-token `Issue.Move` authority & step-binding guard (`I3`)**:
  - An active issue run token (`scope == 'issue'`, `is_guest == false`) calling `POST /api/issues/{issue}/move` to a different non-`done` status MUST pass under the locked `issues (5a)` row:
    1. **Workflow step binding (`runs.workflow_step`)**: if the run was launched for a workflow step (`run.workflow_step != ''`) and the issue's current `status_key != run.workflow_step`, reject with **`409 Conflict` (`code: "workflow_step_moved"`)** — a stale attempt cannot undo a move made after the issue left its step!
    2. **Acting owner check**: the run's `agent_id` MUST currently be the issue's assignee (`assignee_type == 'agent' && assignee_id == run.agent_id`) OR an active member/leader of the issue's assigned squad (`assignee_type == 'squad' && assignee_id == run.squad_id`) — prevents a stale attempt from moving a card after ownership moved on!
    3. **Self-start guard**: if destination step's resolved recipient `agent_id == actor.ID`, update assignee if needed and do NOT auto-enqueue a self-run.
- **Immutable workflow snapshot**:
  - Stored in `runs.workflow_step` (step status key when triggered on a workflow step) and `runs.trigger_context` (preserved across retry): `{workflow_id, step_status_key, step_instructions, next_status_key, back_status_key}`.

### 1.4 Comment `@`-Routing, Coalescing, Busy-Run 4 Actions & Idempotency (`B5–B7`, `I1`, `I2`, `I9`)

- **Client Idempotency (`I9`)**:
  - `POST /api/issues/{issue}/comments` and `POST /api/chats/{id}/messages` accept optional `client_op_id` (trimmed string, 1–64 non-control chars).
  - Persisted on `comments.client_op_id` / `chat_messages.client_op_id` with partial unique index scoped to `(workspace_id, issue_id/chat_id, author_type, author_id, client_op_id)`.
  - On matching retry (same `client_op_id` and same body/reply_to/attachments), return `200 OK` with the previously committed comment/message and its resulting run/input summary without creating duplicate runs or handoffs. On mismatched payload reuse, return `409 Conflict` (`code: "client_op_conflict"`). A rolled-back `409 busy_runs_require_action` leaves `client_op_id` unused so the resolved send reuses it cleanly.
- **Mention validation (`M2`)**:
  - Unlock `agent` (must be active in workspace) and `squad` (must be active with active leader in workspace) in `validateCommentMentions`. Invalid/cross-workspace mentions return **`400 Bad Request`** (`code: "validation_error"`, consistent with Baton's existing `writeValidationError`).
  - Comment edits (`PATCH /api/comments/{id}`) do not trigger runs.
- **Deterministic routing precedence**:
  1. `/note` prefix → zero runs.
  2. Freshly locked `issue.status_key == 'backlog'` → zero runs.
  3. **Explicit `@agent` / `@squad` mentions present**:
     - Resolve each active `@agent` and active `@squad`'s active leader. If both `@squad` and its leader `@agent` are explicitly named in the same comment, **squad context takes precedence** for that agent (`I1`). If two different `@squad` aliases resolve to the same leader in one comment, keep the first squad in mention order and attach both squad IDs as context notes (`I1`).
     - Deduplicate by `agent_id`, removing `actor.ID` if `actor.Type == 'agent'`.
     - If commenter is a **non-leader member** acting for an active squad (resolved from commenter's locked source run `squad_id` or issue squad owner) in `direct_handoff` mode and mentions another active agent member of that same squad (not the leader), evaluate the 2 caps below; if over cap, redirect that target to the squad leader (never waking both the blocked peer and leader).
     - If commenter is a **squad leader** (own squad issue or guest squad thread) naming active squad members, tag each routed target with `squad_id`, `squad_role = 'member'`, `is_guest = sourceRun.IsGuest` (`I1`).
  4. **No explicit `@agent` / `@squad` mentions**:
     - If commenter is an agent acting as a **non-leader squad member** (from its locked source run `squad_id`):
       - If `direct_handoff` and the comment explicitly `@`-mentions an active **human squad member** → wait for that human (**zero agent runs**).
       - Otherwise → route back to the **squad leader** (`outcome = 'leader_return'` in `leader_dispatch`; `outcome = 'escalated_no_next'` in `direct_handoff`), preserving `squad_id` and `is_guest`.
     - If commenter is the **squad leader** → zero runs.
     - If comment explicitly `@`-mentions human members only → zero runs.
     - If reply (`reply_to_id != nil`):
       - Direct parent (`reply_to_id`): if author is an agent (and not self) → if active, route to it (inheriting `squad_id` / `is_guest` from the thread's squad context if any, `I1`); if archived, zero runs.
       - Else scan non-deleted, non-`/note` comments in the thread (`id = root_id OR root_id = root_id`) ordered `created_at DESC, id DESC`: take the **most recent agent author** (excluding self). If active, route to it (preserving thread squad context); if archived or none exists (human-only thread), zero runs.
     - If top-level comment:
       - Active `agent` issue assignee → route to it.
       - Active `squad` issue assignee with active leader → route to leader (`squad_id`, `squad_role = 'leader'`, `is_guest = false`).
       - Otherwise → zero runs.
- **Durable `run_inputs` for ALL triggering comments (`B7`, `I1`)**:
  - Every routed comment — including the **first** comment that creates a new `queued` run, every **coalesced** comment on an existing `queued` run, every **queued follow-up**, every **restart**, and every **live steer** — writes a `run_inputs` row storing immutable per-input context: `(run_id, kind, source_comment_id, source_run_id, root_id, author_type, author_id, body, squad_id, squad_role, is_guest, status)`.
  - **Context-compatible coalescing (`I1`)**: A newly routed comment coalesces into an existing `queued` run on `(ws, agent, issue)` ONLY if `(existing.squad_id == target.squad_id && existing.is_guest == target.is_guest)`. If incompatible (e.g., two different guest squads sharing one leader on separate threads), enqueue a separate `queued` run so delegation contexts never collide!
- **Busy-run 4 actions (`B7`)**:
  - Request body accepts `busy_actions: Record<agentId, { action: "steer" | "queue" | "restart" | "ignore", target_run_id?: string }>`.
  - After acquiring recipient `agents (9b, FOR UPDATE)` and locking active + queued `runs (11, id asc)`:
    - If a caller supplies `target_run_id` for `steer` or `restart` and NO active run matches that exact `target_run_id` (even if the run just finished and there is now no active run!) → roll back and return **`409 Conflict` (`code: "busy_run_state_changed"`)** with refreshed `details.busy_recipients`.
    - If any recipient has an active run and a human caller omitted `busy_actions[agent_id]` → roll back and return **`409 Conflict` (`code: "busy_runs_require_action"`)** with `details.busy_recipients: [{agent_id, agent_name, run_id, status, steerable}]`.
    - `steer` requires `active.status == 'running' && active.steerable == true` AND `len(attachment_ids) == 0`; else **`409 Conflict` (`code: "run_not_steerable"`)**.
    - **`restart` rule for previously queued inputs (`B7`)**: cancel `target_run_id`, revoke its tokens, mark any pending `steer_comment` inputs on `target_run_id` as `superseded`; if a compatible `queued` successor already exists on `(ws, agent, issue)`, append the new comment to it (preserving earlier queued inputs in chronological order and updating `trigger_kind = 'restart'`), else enqueue a new `queued` run (`trigger_kind = 'restart'`) with this comment as its first `run_inputs` row!
    - **Agent callers** (run token) default to `queue` for any busy peer recipient.
  - **Claim boundary freeze & prompt budget (`B7`)**:
    - At `Run.Claim`, `ClaimRun` stamps `run_inputs.bundled_at = claimed_at` on all `kind IN ('initial_comment','coalesced_comment','followup_comment','restart_comment')` rows of that run (`status = 'delivered'`).
    - On undelivered-claim compensation (`requeueUndeliveredRun`), `bundled_at` is preserved/re-read on next claim, so zero inputs are lost.
    - Prompt assembly caps total bundled comment text at **64 KiB** (preserving the newest triggering comments in full and prepending an explicit `"[Earlier comments truncated — use baton_issue_get / baton_issue_comments to read full thread]"` notice if exceeded).

### 1.5 Squad Collaboration, Caps & Archival (`B12`, `B13`, `I2`)

- **Structure & validation**:
  - Unique active name per workspace (case-insensitive), `mode` (`leader_dispatch` | `direct_handoff`), active `leader_agent_id` (always enrolled in `squad_members`), `squad_members` (`agent` | `member`, `role` ≤ 500 runes).
  - Removing the current leader from `squad_members` without setting a new active `leader_agent_id` returns **`400 Bad Request`** (`code: "validation_error"`).
  - `Squad.Update` fencing (`B13`): if `leader_agent_id` changes or a member is removed, under `squads (9a) → agents (9b) → runs (11, id asc)`, cancel any still-`queued` squad runs for the removed member (or stale queued squad runs whose role no longer matches) so `Claim` cannot run an evicted member!
- **Exact `direct_handoff` cap accounting (`I2`)**:
  - Sample `now` once AFTER acquiring `issues (5a)` `FOR UPDATE`.
  - **Durable reset point**: A squad-scoped reset row (`squad_handoffs.outcome = 'leader_intervention'`) is inserted ONLY when the squad leader **actually posts a non-`/note` comment** on the issue (human-or-agent leader reply) — NEVER merely by enqueuing an escalation to an offline leader, and unaffected by later comment deletion!
  - **3 back-and-forth rounds per pair**: Count **completed alternating exchanges** for the unordered pair `{A, B} = {min(from, to), max(from, to)}` among `outcome = 'direct'` rows for `(workspace_id, issue_id, squad_id)` strictly AFTER the latest `outcome = 'leader_intervention'` row:
    - Walk legs in chronological order: each alternating pair (`A→B` followed by `B→A`, or `B→A` followed by `A→B`) increments `rounds++`. (Also guard against repeated same-direction spam: cap total direct legs for the pair since last `leader_intervention` at `6` as well, so both 3 alternating rounds AND 6 same-pair legs trigger escalation!).
    - On `rounds >= 3 || pair_legs >= 6`, redirect to leader with `outcome = 'escalated_pair_limit'`.
  - **20 handoffs / 24h rolling window**: Count ALL `outcome = 'direct'` rows on `(workspace_id, issue_id)` with `created_at > now - interval '24 hours'` (strictly greater so an entry exactly 24h old is expired!). Only **effected** direct handoffs insert a `'direct'` row (excluded: `ignore`, rollback, idempotent replay). At `count >= 20`, redirect to leader (`outcome = 'escalated_window_limit'`). If one comment names 2 peers when `count == 19`, peers are processed in deterministic sorted-ID order: first gets slot 20 (`direct`), second escalates to leader (`escalated_window_limit`).
  - **Member failure escalation (`B8`, `I7`)**: Inside `finishRun`, when a non-leader member run exhausts retries (`permanent`, `attempt >= 2`, or member archived during run) and the squad + leader are active, record `squad_handoffs (outcome = 'escalated_failure', run_id = failed.ID)` (deduplicated by unique index on `(run_id) WHERE outcome = 'escalated_failure'`) and enqueue a leader run (`trigger_kind = 'squad_escalation'`, preserving `is_guest`). Issue stays `in_progress` because the leader run is pending.
- **Squad archival (`B12`, `B13`)**:
  - Irreversible `POST /api/squads/{id}/archive` under `workspaces (1) → workflows (3, id asc) → issues (5a, id asc) → squads (9a) → agents (9b) → runs (11, id asc)`:
    - If former leader is **active**: transfer squad-owned issues to `(agent, leader_agent_id)` (activity reason `squad_archived`, zero new runs); transfer squad workflow step handlers to `(agent, leader_agent_id)`; convert any `queued` leader runs for this squad to plain agent runs (`squad_id = NULL`); cancel any `queued` non-leader member runs for this squad.
    - If former leader is **already archived**: clear squad-owned issues' assignee to `NULL` (activity reason `squad_archived`, zero runs); set squad workflow step handlers to `('none', NULL)`; cancel any `queued` runs for this squad.

### 1.6 Pi 1.6.1 `--mode rpc` & Reliable Steering Lifecycle (`B9`, `B10`, `I6`, `M1`)

- **Default mode note (`I8`)**: Design doc §5.5 selected `--mode json` for Plan 3 before live steering existed; Plan 4 promotes **`--mode rpc`** as the default for all new runs so every live run is steerable without process upgrade, while keeping `--mode json` in `server/pkg/agent/pi` and accurately labeling historical Plan 3 runs as `run_mode = 'json'`.
- **Exact startup & session ID discovery (`B9`, `I6`, `M1`)**:
  1. Launch `pi --mode rpc --no-approve --extension builtin:mcp --extension <dir>/baton-tools.ts [...]` (NO `--print`).
  2. Start continuous stdout LF-only reader BEFORE writing any stdin command.
  3. **Session continuity check (`B9`)**: Before passing `--session-id <stored>` to Pi, daemon verifies a matching session file exists in `SessionDir` (scanning `<SessionDir>/*<stored>*.jsonl` / header check). If missing (e.g., new machine or cleared dir), omit `--session-id` so Pi creates a fresh session AND use the bundle's bounded server transcript!
  4. Immediately write `{"id":"init-state","type":"get_state"}\n` and parse `data.sessionId` from its correlated `response` (emitting it on `session.SessionID()` so `PutSession` persists it!).
  5. Write `{"id":"prompt-1","type":"prompt","message":"..."}\n`. Handle all 4 outcomes (`I6`):
     - `success: true, disposition: "started" | "queued"` → daemon calls monotonic `StartRun(steerable: true)` (`UPDATE runs SET steerable = true WHERE ... AND status = 'running' AND steerable = false`), publishing `run:changed`.
     - `success: true, disposition: "handled"` → extension consumed prompt without LLM run; close stdin cleanly and report `Outcome: "completed"` (valid even without a final assistant message!).
     - `success: false` → treat as run failure (`Outcome: "failed"`, classified error).
     - Process exits / fast-settles before `StartRun(steerable: true)` completes → skip ready upgrade and proceed directly to `FinishRun`.
  6. **Extension UI handling (`M1`)**: Only **dialog** `extension_ui_request` methods (`select`, `confirm`, `input`, `editor`) get an automatic `{"type":"extension_ui_response","id":req.ID,"cancelled":true}\n` reply. Fire-and-forget methods (`notify`, `setStatus`, `setWidget`, `setTitle`, `set_editor_text`) are ignored without replying.
- **Serialized daemon steer / settle / shutdown state machine (`B10`)**:
  - One mutex-protected state machine per RPC session tracks `phase ∈ {running, settling, closed}` and `inFlightSteers`.
  - If `agent_settled` arrives while `inFlightSteers == 0`: transition `phase = settling` immediately, reject any subsequent `Steer()` with `errSessionSettled` (definitely unsent — NEVER write to an idle Pi session where `_queueUserInput` would falsely return `success: true`!), and close stdin!
  - If `Steer(ctx, inputID, message)` is called while `phase == running`:
    - Check daemon's per-run cache `inputOutcome[inputID]`: if already `delivered` or `failed`, DO NOT rewrite Pi stdin — just re-run the HTTP `AckRunInput`!
    - Otherwise write `{"id": inputID, "type": "steer", "message": message}\n` and wait for Pi's correlated `response`.
    - If Pi returns `success: true` (disposition `"queued"` or `"handled"`): cache `delivered` and retry HTTP `AckRunInput(status="delivered")` until acknowledged or terminal fence.
    - If Pi returns `success: false` or `phase != running` before write: cache `failed` and post `AckRunInput(status="failed", reason=...)`.
    - **Ambiguous delivery (`delivery_unknown`)**: If stdin write succeeded but Pi crashes / disconnects / times out before sending a `response`, cache `uncertain` and post `AckRunInput(status="uncertain", reason="process ended before steer acknowledgement")`.
    - Similarly, inside `FinishRun` / `RunSweeper`, any `run_inputs` row still `pending` when a run terminates is transitioned to:
      - `failed` if `steerable == false` (daemon never even reached RPC ready state → definitely unsent; eligible for automatic chat fallback!), OR
      - `uncertain` if `steerable == true` and run ended without explicit `failed` ack (could have been received by Pi right before disconnect → NOT auto-duplicated; surfaced in UI with manual "作为新消息重新发送" action!).
    - **Honest UI copy**: `delivered` displays `"已送达当前运行"` (meaning Pi acknowledged queueing/accepting the instruction), `pending` displays `"正在送达..."`, `uncertain` displays `"送达状态未确认（可重发）"`, `failed` displays `"未能送达（可作为新运行发送）"`.
- **`FinishRun` payload & `FinalText` cap (`I6`)**:
  - `POST /api/daemon/runs/{id}/finish` gets a dedicated **512 KiB** JSON request body limit (instead of the shared 64 KiB `readJSON` helper), and enforces a **256 KiB UTF-8** decoded cap on `FinalText` server-side.

### 1.7 Private Direct Chat Mechanics (`B11`, `I7`, `I10`)

- **Monotonic turn sequencing (`I10`)**:
  - `chats.next_turn_seq bigint NOT NULL DEFAULT 0` incremented under `chats (5b)` lock on every user message (`chat_messages.turn_seq`).
  - Each queued chat run records `runs.chat_turn_seq = msg.turn_seq` and `runs.trigger_context = {user_message_id, turn_seq}`.
  - When building a fresh-session prompt (no valid local Pi session file), `loadExecutionBundle` fetches `chat_messages WHERE chat_id = $id AND turn_seq <= $run.chat_turn_seq AND (steered_run_id IS NULL OR steered_run_id = $run.id)` ordered `turn_seq ASC, created_at ASC`, capped to the last 40 messages / 64 KiB — guaranteeing a queued turn NEVER sees future queued messages!
- **FIFO Claim & Transient Retry (`B13`, `I7`)**:
  - `ListClaimCandidates` uses a `UNION ALL` of issue candidates (priority/created order) and chat candidates (`chat_turn_seq ASC, created_at ASC, id ASC`).
  - Under `agents (9b)` lock in `claimRunCandidate`, a chat run MUST verify it is the **earliest queued turn** (`NOT EXISTS` earlier `queued` run for the same `chat_id` with smaller `(chat_turn_seq, created_at, id)`) AND `NOT HasActiveAgentChatRun`, handling `23505` on `runs_active_chat_session_unique`.
  - Transient chat run failure (`attempt < 2`, agent active, chat not deleted/archived): `finishRun` enqueues a retry (`attempt = 2`, SAME `chat_turn_seq` so retry claims ahead of later queued turns!) and clears `agent_chat_sessions` if the failed run was a resumed session so attempt 2 starts fresh with server transcript.
- **Stop & Durable Draft Recovery (`B11`)**:
  - `POST /api/chats/{id}/runs/{run_id}/stop` locks `chats (5b) → runs (11) → run_inputs (12)` FIRST, then reads committed `run_events` for `run_id` in a fresh query inside the same tx:
    - **Idempotent replay**: if `run_id` is already `cancelled`, return its stored outcome (including `chats.pending_draft_recovery` if still present for this `run_id`).
    - **Exact text reconstruction (no double-counting)**: walk `run_events` ordered `seq ASC`; maintain a map of completed assistant blocks from `message_end` payloads plus trailing `text_delta` chunks emitted strictly after the last `message_end`. Ignore `thinking` deltas when checking assistant text.
    - **Has output** (non-empty reconstructed text OR any `tool_start`/`tool_end` event): mark run `cancelled`, revoke tokens, upsert assistant `chat_messages (status='cancelled', body=reconstructedText)` (deduplicated by `chat_messages_assistant_run_unique`), return `{status: "cancelled", restored_draft: null}`.
    - **Zero output**: mark run `cancelled`, revoke tokens, mark pending steers `failed`, delete the initiating `user` message (and any steered `user` messages attached solely to this never-started attempt, joining their bodies in order if multiple), save `{run_id, body}` into `chats.pending_draft_recovery jsonb`, and return `{status: "cancelled", restored_draft: body}`.
    - Web client merges `pending_draft_recovery.body` into the composer draft (preserving any newer draft text the user already typed!) and calls `POST /api/chats/{id}/draft-recovery/ack` to clear `pending_draft_recovery` so reload or a lost Stop HTTP response NEVER loses the user's input!
- **Executor directory/session serialization (`I7`)**:
  - Daemon acquires its `DirLocks` entry keyed by canonical workdir (`<DataDir>/chats/<chat_id>` for chat, worktree/local path for issue) and holds it through Pi process exit, cleanup, and `FinishRun` — so even if a server `restart` cancels run 1 and makes run 2 immediately claimable, run 2 waits for run 1's Pi process to finish shutting down before touching the session dir!

---

## 2. Database Migrations (`023`–`025`) & Populated Upgrade Gate (`I5`)

- **`023_squads.up.sql` / `.down.sql`**:
  - `squads` (`id`, `workspace_id`, `name`, `description`, `instructions`, `mode CHECK IN ('leader_dispatch','direct_handoff')`, `leader_agent_id`, `created_by`, `archived_at`, `created_at`, `updated_at`), `squads_workspace_active_name` unique index, `squads_workspace_idx`.
  - `squad_members` (`workspace_id`, `squad_id`, `member_type CHECK IN ('agent','member')`, `member_id`, `role`, `position`, `created_at`, PK `(squad_id, member_type, member_id)`), `squad_members_workspace_idx`, `squad_members_member_idx (workspace_id, member_type, member_id)`.
  - `squad_handoffs` (`id`, `workspace_id`, `issue_id`, `squad_id`, `from_agent_id`, `to_type CHECK IN ('agent','member')`, `to_id`, `comment_id`, `run_id`, `outcome CHECK IN ('direct','escalated_pair_limit','escalated_window_limit','escalated_no_next','escalated_failure','leader_return','leader_intervention')`, `created_at`), `squad_handoffs_issue_created_idx (workspace_id, issue_id, created_at DESC, id DESC)`, `squad_handoffs_issue_squad_idx (workspace_id, issue_id, squad_id, created_at DESC, id DESC)`, `squad_handoffs_failure_run_unique ON squad_handoffs (run_id) WHERE outcome = 'escalated_failure' AND run_id IS NOT NULL`.
  - `issues`: index `issues_workspace_assignee_idx (workspace_id, assignee_type, assignee_id) WHERE assignee_type IS NOT NULL` (fast `Squad.Archive` discovery!).
  - `comments`: `ALTER TABLE comments ADD COLUMN client_op_id text;` + `CREATE UNIQUE INDEX comments_client_op_unique ON comments (workspace_id, issue_id, author_type, author_id, client_op_id) WHERE client_op_id IS NOT NULL;`.
- **`024_chats.up.sql` / `.down.sql`**:
  - `chats` (`id`, `workspace_id`, `owner_user_id`, `agent_id`, `title`, `next_turn_seq bigint NOT NULL DEFAULT 0`, `pending_draft_recovery jsonb`, `archived_at`, `created_at`, `updated_at`) + `chats_owner_idx (workspace_id, owner_user_id, archived_at, updated_at DESC, id DESC)`.
  - `chat_messages` (`id`, `workspace_id`, `chat_id`, `turn_seq bigint NOT NULL`, `role CHECK IN ('user','assistant')`, `author_type CHECK IN ('member','agent')`, `author_id`, `body`, `run_id`, `steered_run_id`, `client_op_id text`, `status CHECK IN ('committed','cancelled','failed')`, `created_at`, `updated_at`) + `chat_messages_chat_seq_idx (workspace_id, chat_id, turn_seq ASC, created_at ASC, id ASC)` + `chat_messages_assistant_run_unique ON chat_messages (workspace_id, run_id) WHERE role = 'assistant' AND run_id IS NOT NULL` + `chat_messages_client_op_unique ON chat_messages (workspace_id, chat_id, author_id, client_op_id) WHERE client_op_id IS NOT NULL`.
  - `agent_chat_sessions` (`workspace_id`, `chat_id` PK, `owner_user_id`, `agent_id`, `runtime_id`, `session_id`, `updated_at`).
- **`025_runs_collaboration_and_steering.up.sql` / `.down.sql`**:
  - `runs`:
    - `ALTER TABLE runs ALTER COLUMN issue_id DROP NOT NULL;`
    - Add `chat_id uuid`, `chat_turn_seq bigint`, `squad_id uuid`, `is_guest boolean NOT NULL DEFAULT false`, `workflow_step text NOT NULL DEFAULT ''`, `trigger_context jsonb NOT NULL DEFAULT '{}'::jsonb`, `run_mode text NOT NULL DEFAULT 'json' CHECK (run_mode IN ('json', 'rpc'))` *(historical Plan 3 rows accurately labeled `'json'`; new Plan 4 inserts explicitly pass `'rpc'`)*, `steerable boolean NOT NULL DEFAULT false`.
    - Update `trigger_kind` CHECK: `('assign','workflow','mention','reply','squad_dispatch','squad_handoff','squad_escalation','chat','retry','restart','followup')`.
    - Add `CHECK ((issue_id IS NOT NULL AND chat_id IS NULL) OR (issue_id IS NULL AND chat_id IS NOT NULL))`.
    - Replace `runs_active_session_unique` with:
      - `runs_active_issue_session_unique ON runs (workspace_id, agent_id, issue_id) WHERE issue_id IS NOT NULL AND status IN ('claimed', 'running')`
      - `runs_active_chat_session_unique ON runs (workspace_id, agent_id, chat_id) WHERE chat_id IS NOT NULL AND status IN ('claimed', 'running')`
    - Add `runs_chat_idx ON runs (workspace_id, chat_id, created_at DESC, id DESC) WHERE chat_id IS NOT NULL`, `runs_chat_queue_idx ON runs (workspace_id, chat_id, chat_turn_seq ASC, created_at ASC, id ASC) WHERE chat_id IS NOT NULL AND status = 'queued'`, `runs_squad_queued_idx ON runs (workspace_id, squad_id) WHERE squad_id IS NOT NULL AND status = 'queued'`.
  - `run_tokens`:
    - `ALTER TABLE run_tokens ALTER COLUMN issue_id DROP NOT NULL;`
    - Add `chat_id uuid`, `scope text NOT NULL DEFAULT 'issue' CHECK (scope IN ('issue', 'chat'))`, `CHECK ((scope = 'issue' AND issue_id IS NOT NULL AND chat_id IS NULL) OR (scope = 'chat' AND issue_id IS NULL AND chat_id IS NOT NULL))`.
  - `run_inputs`:
    - (`id`, `workspace_id`, `run_id`, `kind CHECK IN ('initial_comment','coalesced_comment','followup_comment','restart_comment','steer_comment','steer_chat')`, `source_comment_id`, `source_chat_message_id`, `source_run_id`, `root_id`, `squad_id`, `squad_role text NOT NULL DEFAULT '' CHECK (squad_role IN ('','leader','member'))`, `is_guest boolean NOT NULL DEFAULT false`, `author_type`, `author_id`, `body`, `status CHECK IN ('pending','delivered','failed','uncertain','fallback_queued','superseded')`, `failure_reason text NOT NULL DEFAULT ''`, `fallback_run_id`, `bundled_at timestamptz`, `delivered_at timestamptz`, `created_at`, `updated_at`).
    - Enforce source XOR: `CHECK ((kind = 'steer_chat' AND source_chat_message_id IS NOT NULL AND source_comment_id IS NULL) OR (kind <> 'steer_chat' AND source_comment_id IS NOT NULL AND source_chat_message_id IS NULL))`.
    - Enforce fallback invariant: `CHECK ((status = 'fallback_queued' AND fallback_run_id IS NOT NULL) OR (status <> 'fallback_queued' AND fallback_run_id IS NULL))`.
    - Unique indexes: `run_inputs_run_comment_unique (run_id, source_comment_id) WHERE source_comment_id IS NOT NULL`, `run_inputs_run_chat_msg_unique (run_id, source_chat_message_id) WHERE source_chat_message_id IS NOT NULL`, `run_inputs_fallback_run_unique (fallback_run_id) WHERE fallback_run_id IS NOT NULL`.
    - Query index: `run_inputs_run_created_idx (workspace_id, run_id, created_at ASC, id ASC)`.
  - **`025_runs_collaboration_and_steering.down.sql`**: begins with a `DO $$ ... $$` guard raising an exception if any `runs.chat_id IS NOT NULL`, `run_tokens.chat_id IS NOT NULL`, or non-legacy `trigger_kind` rows exist, refusing destructive data loss cleanly (`I5`).

---

## 3. Frozen HTTP, Realtime & Error Contracts (Shared by T6 & T7 — `I8`, `M2`)

### 3.1 Status Codes (`M2`)
- `400 Bad Request` (`code: "validation_error"`): invalid inputs, invalid mentions, removing current leader without replacement, invalid `busy_actions` shape.
- `403 Forbidden` (`code: "forbidden"`): non-admin writing squads, chat run token calling any write route, guest squad run calling `Issue.Move`, run token touching wrong issue or `done`.
- `404 Not Found` (`code: "not_found"`): missing resource, non-owner accessing another user's private chat, or any chat run ID passed to generic `/api/runs/*`.
- `409 Conflict`:
  - `code: "busy_runs_require_action"` / `code: "busy_run_state_changed"` / `code: "run_not_steerable"` — includes `error.details.busy_recipients: Array<{ agent_id, agent_name, run_id, status, steerable }>`.
  - `code: "client_op_conflict"` — `client_op_id` reused with different payload.
  - `code: "squad_name_conflict"`, `code: "squad_already_archived"`, `code: "chat_archived"`, `code: "run_input_not_recoverable"`, `code: "workflow_step_moved"`.

### 3.2 Endpoints
- **Squads**:
  - `GET /api/squads?include_archived=false` → `{ squads: Squad[] }` (accessible to members & run tokens)
  - `GET /api/squads/{id}` → `{ squad: Squad }` (includes ordered `members: SquadMember[]`)
  - `POST /api/squads` (admin) → `{ name, description?, instructions?, mode, leader_agent_id, members: [{member_type, member_id, role}] }` → `201 { squad }`
  - `PATCH /api/squads/{id}` (admin) → partial update (`name`, `description`, `instructions`, `mode`, `leader_agent_id`, `members`) → `200 { squad }`
  - `POST /api/squads/{id}/archive` (admin) → `200 { squad, transferred_issues: number, transferred_workflow_steps: number }`
- **Comments & Run Inputs**:
  - `POST /api/issues/{issue}/comments` → `{ body, reply_to_id?, attachment_ids?, client_op_id?, busy_actions? }` → `201` (or `200` on idempotent replay) `{ comment, triggered_runs: RunSummary[], run_inputs: RunInput[] }`
  - `GET /api/runs/{id}/inputs` (issue-scoped only) → `{ inputs: RunInput[] }`
  - `POST /api/runs/{id}/inputs/{input_id}/fallback` (issue-scoped member only, when `status IN ('failed','uncertain')`) → `200 { input: RunInput, run: RunSummary }`
- **Direct Chats** (all `RequireUser`, strictly `owner_user_id == user.ID`):
  - `GET /api/chats?include_archived=false&limit=50&cursor=...` → `{ chats: Chat[], next_cursor: string | null }`
  - `POST /api/chats` → `{ agent_id, title? }` → `201 { chat }`
  - `GET /api/chats/{id}?limit=100&before_turn_seq=...` → `{ chat, messages: ChatMessage[], active_run: Run | null, queued_runs: Run[], pending_draft_recovery: { run_id, body } | null }`
  - `PATCH /api/chats/{id}` → `{ title }` → `200 { chat }`
  - `POST /api/chats/{id}/messages` → `{ body, client_op_id?, busy_action?: "steer" | "queue", target_run_id? }` → `201` (or `200` on replay) `{ message: ChatMessage, run: Run | null, run_input: RunInput | null }`
  - `GET /api/chats/{id}/runs/{run_id}/events?after_seq=0&limit=200` → `{ events: RunEvent[], next_after_seq, has_more }`
  - `POST /api/chats/{id}/runs/{run_id}/stop` → `200 { run: Run, restored_draft: string | null }`
  - `POST /api/chats/{id}/draft-recovery/ack` → `{ run_id }` → `204`
  - `POST /api/chats/{id}/archive` & `POST /api/chats/{id}/restore` → `200 { chat }`
  - `DELETE /api/chats/{id}` → `204`
- **Daemon Endpoints**:
  - `POST /api/daemon/runs/{id}/start` → `{ runtime_id, generation, steerable?: boolean }` → `200 { run_id, status, steerable, started_at }`
  - `POST /api/daemon/runs/{id}/heartbeat` → returns `{ ..., pending_inputs: Array<{ id, text }> }`
  - `POST /api/daemon/runs/{id}/inputs/{input_id}/ack` → `{ runtime_id, generation, status: "delivered" | "failed" | "uncertain", failure_reason? }` → `200 { input_id, status, fallback_run_id? }`
  - `POST /api/daemon/runs/{id}/finish` (512 KiB body limit) → adds `final_text?: string`
- **Realtime Events**:
  - Workspace-wide: `squad:changed`, `run_input:changed` (for issue runs).
  - Strictly owner-only (`UserID = &chat.OwnerUserID`): `chat:changed`, `chat:deleted`, `chat_message:changed`, and chat-scoped `run:changed`, `run_event:created`, `run_input:changed`.
  - Wire `Run` / `RunChanged` DTOs include explicit `scope: "issue" | "chat"`, `issue_id: string | null`, `chat_id: string | null`, `squad_id: string | null`, `steerable: boolean`, `run_mode: "json" | "rpc"`.

---

## 4. Execution Waves, Disjoint Lanes & Compile Gates (`I8`)

Gemini (`antigravity/gemini-4-neon`) and Codex (`codex/gpt-6.2-sol`) implement in parallel across strictly disjoint lanes; Codex (`codex/gpt-6.2-astra`) performs independent adversarial review at every wave gate.

| Wave | Task | Owner | Disjoint File Lane & Compile Gate |
| --- | --- | --- | --- |
| **W0** | **T1: Migrations `023`–`025`, SQLc, `AGENTS.md` Lock Order & Nullable Caller Prep** | Sol | `server/migrations/023..025*`, `server/pkg/db/queries/*`, `server/pkg/db/generated/*`, `AGENTS.md`, plus minimal compile-only `pgtype.UUID` adjustments in existing `server/internal/{service,handler}` callers so `go test ./server/...` compiles & passes at W0! |
| **W0** | **T2: Wire Protocol & Pi 1.6.1 `--mode rpc` Adapter** | Gemini | `server/pkg/protocol/*`, `server/pkg/agent/*` (additive optional `SteerableSession` interface + `RunOptions.Mode` `"rpc"` & `"json"`, `get_state` session discovery, serialized steer/settle/shutdown, dialog-only `extension_ui_request` cancel, `BATON_RUN_SCOPE=chat` in `baton-tools.ts`). Scoped gate: `go test -race ./pkg/protocol/... ./pkg/agent/...`. |
| **W1A** | **T3: Squads Service, Workflow Squad Support & Squad Archival** | Sol | `server/internal/service/{squad*.go,workflow*.go}` + tests. Gate: `go test -race ./internal/service/...`. |
| **W1A** | **T4: `daemonws` Steer + Daemon RPC Runner, Prompt Builders, Chat Scratch Dir & CLI** | Gemini | `server/internal/daemonws/*`, `server/internal/daemon/*`, `server/internal/cli/*`. Gate: `go test -race ./internal/daemonws/... ./internal/daemon/... ./internal/cli/...`. |
| **W1B** | **T5: Workflow Auto-Handoff, Comment `@`-Routing, Coalescing, Busy-Run 4 Actions, Direct Chat Service & Scope-Aware Run Lifecycle** | Sol | `server/internal/service/{issue*.go,mention*.go,comment*.go,chat*.go,run*.go,agent*.go,events.go,actor.go}` (keeps all shared run enqueue/finalize/privacy/token-scope logic in one consistent transaction layer!). Gate: `go test -race ./internal/service/...`. |
| **W2** | **T6: Go HTTP & Audience-Aware Realtime Handlers** | Sol | `server/internal/handler/*`. Gate: `go test -race ./...`. |
| **W2** | **T7: `@baton/core` Squads, Chats, Comments Busy-Actions, Runs & Realtime Sync** | Gemini | `packages/core/*`. Gate: `pnpm --filter @baton/core typecheck && pnpm --filter @baton/core test`. |
| **W3** | **T8: Squads UI, Workflow/Issue Squad Pickers & Shell Navigation** | Gemini | `packages/views/squads/*`, `packages/views/settings/{workflow-editor.tsx,workflow-step-fields.tsx}`, `packages/views/issues/{issue-sidebar.tsx,issue-display.tsx,handoff-confirm.tsx}`, `packages/views/agents/actor-options.tsx`, `packages/views/layout/app-shell.tsx`, `packages/views/i18n/zh-squads.ts`, `apps/web/app/[slug]/squads/*`. |
| **W3** | **T9: Comment `@`-Picker, Busy-Run 4-Action Dialog, Steer Status & 5 Plan 3 QA Polish Items** | Sol | `packages/views/issues/{comment-editor.tsx,comment-thread.tsx,busy-run-dialog.tsx,mention-popover.tsx}`, `packages/views/runs/*`, `packages/views/agents/{agent-detail-page.tsx,agent-form.tsx,generate-agent-dialog.tsx}`, `packages/views/skills/skill-import-dialog.tsx`, `packages/views/projects/resources-panel.tsx`, `packages/views/i18n/zh-collab.ts`. |
| **W3** | **T10: Private Direct Chat UI** | Gemini | `packages/views/chats/*`, `packages/views/i18n/zh-chats.ts`, `apps/web/app/[slug]/chats/*`. |
| **W3-Glue** | **Barrel & i18n Merge** | Coordinator (Neon) | Wire `packages/views/i18n/zh.ts` + `packages/views/index.ts` exports from T8/T9/T10 and run `pnpm typecheck && pnpm lint && pnpm test && pnpm build`. |
| **W4** | **T11: Full-Stack Playwright E2E (Fake RPC Pi), README & Final `make check`** | Sol | `e2e/*`, `README.md`. Final gate: `env -u NO_COLOR BATON_E2E_SERVER_PORT=28080 make check`. |

---

## 5. Mandatory Verification & Concurrency Barrier Matrix

1. **Privacy & Auth (`B1–B4`, `I4`)**:
   - Unrelated member and workspace admin get `404` on `/api/chats/{id}*`, `/api/runs/{chatRunId}*`, and zero WS frames on chat send, streaming events, generation-replacement sweep, and delayed post-delete publish.
   - Chat owner passing a chat run ID to generic `/api/runs/{id}` or `/api/runs/{id}/cancel` gets `404`.
   - Chat run token gets `403` on `POST /api/issues`, `POST /api/issues/{issue}/move`, `POST /api/issues/{issue}/comments`, and `200` on read-only issue/squad/agent GETs.
   - Guest squad run token gets `403` on `POST /api/issues/{issue}/move`.
   - Chat deletion with 1 terminal + 1 active run deletes all child rows (`runs`, `run_events`, `run_usage`, `run_inputs`, `run_tokens`, `chat_messages`, `agent_chat_sessions`) and rejects late daemon HTTP calls.
2. **Lock Order & Concurrency Barriers (`B5–B8`, `B12`, `B13`)**:
   - Reversed mention order on two issues simultaneously (deadlock-free).
   - Agent-token comment with attachments (`5a → 6 → 7 → 9a → 9b → 11 → 12`; service-layer lock-order test, while HTTP run tokens retain the existing `403` fence on `attachment_ids`).
   - Two comments on distinct roots at 19 handoffs serialize cleanly: one gets slot 20, one escalates (`escalated_window_limit`).
   - Move into `backlog` racing between comment lookup and exclusive issue lock produces zero runs.
   - `Issue.Update` assigning an unrelated issue to a squad racing against `Squad.Archive` (both orders transfer cleanly or reject archived squad).
   - `Comment.Create` racing against `Run.Claim`, plus `requeueUndeliveredRun` and `restart` with 2 previously queued comments.
   - `AckRunInput` (failed chat steer scheduling fallback) racing against `Chat.Stop` and `Chat.Delete`; `Agent.Archive` racing against `Chat.Send`; `RunSweeper` racing against `FinishRun` for both scopes.
   - Simultaneous member failure and leader archival.
3. **Workflow Auto-Handoff (`I3`)**:
   - `SwitchWorkflow` racing `Issue.Move`; `backlog → todo` vs `backlog → done/cancelled`; agent move triggers next step with snapshot; self-move suppressed; stale agent attempt rejected with `409 workflow_step_moved` when issue left `run.workflow_step` or ownership changed; custom workflow `in_review` handler works while Default workflow `in_review` has `none`.
4. **Pi 1.6.1 RPC & Steer (`B9`, `B10`, `I6`, `I7`, `M1`)**:
   - Fake RPC Pi emitting NO `session` header discovers `sessionId` via `get_state`; missing local session file falls back to fresh session + bounded server transcript; `handled` prompt completes cleanly without assistant text; dialog vs fire-and-forget `extension_ui_request`; 100 KiB `FinalText` with escaped control chars; steer at `agent_settled` boundary (idle rejection), lost HTTP ack cached retry, `uncertain` vs `failed` distinction; daemon holds per-workdir/per-chat lock through shutdown on `restart`.
5. **Squads & Direct Chat (`I1`, `I2`, `I9`, `I10`, `B11`)**:
   - Two guest squads sharing a leader on separate threads; bare leader mention vs `@squad` mention; non-alternating legs vs 3 alternating rounds; escalation to offline leader does NOT reset pair counter; exact 24h expiry instant; `client_op_id` replay & mismatch rejection; 3 queued offline chat turns never see future turns; `Chat.Stop` racing `IngestEvents` (both orders, no double-counted text, thinking-only output, durable `pending_draft_recovery` surviving reload + newer composer draft).
6. **Populated Upgrade & Full Gate (`I5`)**:
   - Populated `022 → 025` migration test (historical runs get `run_mode = 'json'`, safe `025.down` guard) + final `env -u NO_COLOR BATON_E2E_SERVER_PORT=28080 make check` exit `0`.
