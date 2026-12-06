# Message to Task Implementation Plan

**Goal**  
Identify the member sending each bot message and let that member confirm an issue from a text command in Baton.

**Architecture**  
Use PostgreSQL for sender bindings, one-use binding codes and issue drafts. Keep private chat mappings per member. Reuse the issue creation transaction, member inbox and existing create dialog. Deliver receipts to the original conversation after commit.

**Spec**  
docs/superpowers/specs/2026-12-06-message-to-task-design.md. The recommended choices in section 8 are approved.

## Task 1 — Bind bot senders

- Test signed platform events, group addressing, private binding links, expiry, replay, restricted agents, departure and per-member thread ownership.
- Add migration 099 and workspace-scoped sqlc queries. Attribute old mappings to the original chat owner. Keep the existing WeChat owner check.
- Deliver binding codes privately. Ask unbound group participants to contact the bot in a direct message. Authenticate redemption and serialize it with membership changes and channel removal.

## Task 2 — Save command drafts

- Test exact command words, empty titles, multiline descriptions, duplicate delivery and the absence of chat runs.
- Store a seven-day draft and its personal inbox item together. Protect reply credentials, including temporary platform conversation tokens.

## Task 3 — Confirm in Baton

- Check ownership, expiry, concurrent confirmation, discard and normal issue validation at the service boundary.
- Confirm in the existing issue creation transaction. Open the same prefilled dialog on web and desktop. Provide personal binding management and links to processed drafts.

## Task 4 — Reply with the issue

- Deliver the identifier, edited title and issue URL to the originating conversation after successful commit. Exercise failing delivery and verify creation persists.

## Task 5 — Document and verify

- Update both READMEs, architecture and lock order. Check migration upgrade, workspace purge and downgrade.
- Run affected Go packages with the race detector, frontend type and lint checks, affected package tests and the focused Playwright flow and bundle checks against an isolated PostgreSQL 17 instance.
