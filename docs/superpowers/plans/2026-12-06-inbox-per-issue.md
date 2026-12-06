# Inbox Per Issue Implementation Plan

**Goal**  
Show one inbox row per issue, act on the whole issue from that row, and triage the full issue without leaving the inbox.

**Architecture**  
Keep one `inbox_items` row per notification. Group by issue in the list and count queries, and widen per-item actions to the member's notifications on the same issue in the same tab. Reuse the existing `(workspace_id, user_id, issue_id, kind)` index, so no migration is needed. Store the auto-archive level in the existing notification preferences JSON. Reuse the issue detail view inside the inbox page and add a floating action bar.

**Spec**  
docs/superpowers/specs/2026-12-06-inbox-per-issue-design.md. The recommended choices in section 8 are approved.

## Task 1 — Group the list

- Test grouping per issue and tab, pagination by row, unread rows, row count, issue status, returned rows with the number of notifications added while snoozed, notifications without an issue, and guests who cannot see an issue.
- Pick the latest notification of each group with `DISTINCT ON`, then enrich and page the rows. Keep the old item fields filled from the latest notification so installed desktop apps still render one row per item. Count unread rows instead of unread notifications.

## Task 2 — Act on the issue

- Test read, archive, snooze, unsnooze and unarchive over the issue group, mark unread on the latest notification only, the changed count in responses, other members and other tabs left alone, and archive all over listed rows.
- Lock the group in `id` order after any existing locks, update it in one statement, and record the sequence in `docs/architecture/lock-order.md`. The CLI and MCP tools call the same endpoints; add a count column to the CLI table.

## Task 3 — Snooze arrivals

- Test that a new notification on a snoozed issue waits with it and is not counted unread, and that a mention, an assignment, a review request, a final run failure, or all blockers finishing brings the issue back early.
- Apply both in the inbox item insert transaction. Mark waiting arrivals so the returned row can say how many came in.

## Task 4 — Auto-archive handled issues

- Test the three levels, the acting member only, review requests kept, failed-run notices archived for everyone on review, done or closed, and agent runs a member starts by comment, quick action, assignment or rerun.
- Extend the existing finished-issue rule and hook member-started runs at the single run enqueue point. Add the level to notification preferences with `validation` errors for unknown values.

## Task 5 — Triage in the inbox

- Test row rendering, opening the issue at the notified comment, the action bar states, undo, next row, the keys `E H U Z J K ⇧E`, the narrow-screen back link and the local switch that hides the bar.
- Export the issue detail view for embedding, hide its route-only parts, and keep the preview card for notifications without an issue. Load the detail and bar on demand.

## Task 6 — Document and verify

- Update both READMEs, the architecture document and the lock order. Update e2e specs and unit tests that read inbox rows.
- Run the touched Go packages with the race detector, type checks, lint, the touched package tests and the inbox Playwright specs plus the bundle check against an isolated PostgreSQL 17 instance.
