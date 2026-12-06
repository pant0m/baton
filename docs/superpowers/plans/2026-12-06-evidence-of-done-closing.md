# Evidence of Done for Closing Issues Implementation Plan

**Goal** — Let each workspace decide when an agent may complete a top-level issue without a member's review (`allowed`, `checked`, `reviewed`), route gated completions to the right reviewer, and mark and filter issues that an agent completed on its own (`self_completed`).

**Architecture** — Store `agent_issue_completion` on `workspaces`, `self_completed` on `issues`, and `parent_run_id` on `runs` in one migration (109). Enforce the closing gate inside the existing status-change transaction (`IssueService.Move`, `IssueService.update`, and `transitionReview`): while holding the `workspaces` lock and before locking `issue_statuses` or `issues`, decide whether a run token moving a top-level issue to a `done` step may finish directly, redirects into the workflow's `in_review` step with an automatic review round, or is refused because the workflow has no review step that can hold an automatic review. Choose the reviewer in order (issue owner, member creator, run-chain triggering member, project lead, workspace owner) among members who can open the issue. Update `self_completed` in the same issue write and expose it on issue reads, list filters, aggregates, saved views, the issue page, and project insights.

**Spec** — `docs/superpowers/specs/2026-12-06-evidence-of-done-design.md`, section 4.5 and the recommended choices in section 8 (`allowed` default, top-level issues only).

### Task 1 — Storage and workspace setting API

- Add migration 109 (`workspaces.agent_issue_completion` defaulting to `'allowed'`, `issues.self_completed` defaulting to `false`, `runs.parent_run_id` nullable) and test its constraints and round-trip down/up by name suffix.
- Test and implement reading and updating `agent_issue_completion` (`allowed`, `checked`, `reviewed`) on workspace endpoints (`GET /api/me`, `GET /api/workspace`, `POST /api/workspaces`, `PATCH /api/workspace`), restricted to owners and administrators, returning HTTP 400 `validation` with field `agent_issue_completion` on invalid values.

### Task 2 — Closing gate, reviewer chain, and self-completion flag

- Record `parent_run_id` when runs spawn child, retry, failover, continuation, synthesis, or maker-checker runs so reviewer lookup can follow the run chain back to the member who started it.
- Test and implement the three levels on top-level `done` moves by run tokens when no member review already applies: `allowed` keeps current behaviour; `checked` permits closing only when the issue's latest finished run has `evidence == "checked"` and otherwise sends the issue to review; `reviewed` always sends the issue to review. Keep sub-issues and member moves unchanged.
- Test and implement the five-step reviewer fallback (issue owner, member creator, run-chain triggering member, project lead, workspace owner), requiring `MemberCanOpenIssue` on each candidate. When the workflow has no automatic `in_review` step to hold the issue, refuse the move with a structured conflict message naming the rule, the reviewer, and how to hand off the delivery.
- Set `issues.self_completed` when a run token moves an issue to `done` without an approved member review, and clear it when a member approves, completes, or reopens the issue (or when any actor moves it out of `done`). Document the status-locking order in `docs/architecture/lock-order.md`.

### Task 3 — CLI and MCP feedback

- Return completion-review outcome metadata when a `done` move is redirected to `in_review`, and include rule, reviewer, and delivery instructions in both the redirect outcome and the no-review-step error.
- Test `baton issue status` and `baton_move_issue` so agents see which rule applied, who the reviewer is, and the exact command or tool call to attach or submit their delivery.

### Task 4 — Issue filter facet and `@baton/core` schemas

- Test and implement `self_completed` filtering on `GET /api/issues`, `GET /api/issues/aggregate`, saved views (`IssueViewFilters`), and `filter_rules`.
- Test and implement zod parsing in `@baton/core` for `agent_issue_completion` (falling back to `"allowed"` for missing or unknown values) and `self_completed` (defaulting to `false`), plus filter query serialization and saved-view state.

### Task 5 — Workspace settings, issue badge, filters, and project insights UI

- Add `zh-CN` and `en` catalog entries.
- Add the "agents completing issues on their own" setting card in general workspace settings for owners and administrators.
- Show the `self_completed` badge on the issue page, add the `self_completed` facet to the issue filter menu, active filter pills, and advanced filter rules, and show the `self_completed` count in project insights with one-click task filtering.

### Task 6 — Documentation and verification

- Update `README.md`, `README.zh-CN.md`, and `docs/architecture/design.md`, noting that upgrades keep `allowed` until an administrator changes the setting.
- Add end-to-end Playwright coverage for changing the setting, gating an agent completion, and viewing/filtering `self_completed` issues, and run `e2e/document-bundles.spec.ts`.
- Run typecheck, lint, repository lint rules, direct Vitest runs in `@baton/core` and `@baton/views`, and `go test -race` across touched Go packages and migrations against the isolated PostgreSQL 17 instance.
