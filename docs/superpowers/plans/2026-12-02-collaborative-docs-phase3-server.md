# Collaborative Docs Phase 3 Server Implementation Plan

**Goal:** Keep human and API edits visible, attributable and recoverable while allowing standalone Markdown editing.

**Architecture:** PostgreSQL owns content and history. One Hocuspocus process holds an epoch-bound Y.Doc per open document. Go authenticates public requests, signs short-lived tickets and persists revision-checked snapshots on a private listener.

**Tech stack:** Go, sqlc, PostgreSQL 17, Node, Hocuspocus, Yjs, @baton/editor.

**Spec:** docs/superpowers/specs/2026-12-02-collaborative-docs-design.md §§1.1, 4.0, 4.6–4.7.

## Global Constraints

Private worktree and database. No browser UI, Playwright, real agent CLI, external source reuse or push. Migration guard requires continuous numbering so start at 063.

## Review Focus

Check transaction races, unsaved typing during I/O, overlapping recovery edits, stale epoch, access revocation, forged awareness, no-op opens and disabled configuration.

## File Structure and Tasks

- [ ] Storage and private API. Add revision-bound snapshots, epoch initialization, authorization and atomic contributor-aware saves under server/migrations, server/pkg/db and server/internal.
- [ ] Public tickets and WebSocket proxy. Reuse doc visibility, strip credentials and restrict upstream path.
- [ ] Live document service under apps/collab. Test ticket expiry, structural edits, concurrent saves, awareness and capacity with headless clients.
- [ ] API synchronization. Flush pending typing before operations and reconcile committed changes with live state. Check stale restore.
- [ ] Deployment and release. Bundle service, add private Compose service, local command, checksum and upgrade instructions.
- [ ] Verify the thirteen requested cases against the real processes and isolated database, then run Go race, lint, typecheck and touched JavaScript suites.

## Verification Record

Record commands, outcomes and the browser wire contract here after verification.
