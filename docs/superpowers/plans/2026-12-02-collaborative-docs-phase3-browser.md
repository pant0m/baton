# Collaborative Docs Phase 3 Browser Implementation Plan

**Goal:** Edit one document concurrently from web or desktop, retain drafts across transport failures, and keep the existing solo editor usable.

**Architecture:** The document workspace requests a scoped grant. Only an enabled grant imports the Hocuspocus/Yjs binding. The rich editor keeps its existing schema, rendering, menus and decorations. The service owns the live body and its attribution. The revision-aware solo session owns title changes and recovery.

**Spec:** 2026-12-02 collaborative docs design §§1.1, 4.5, 4.6 and 5, plus the phase 3 server plan's browser contract.

## Tasks

- Test and implement authenticated ticket parsing and verify the desktop bridge forwards the collaboration upgrade.
- Test live binding, named awareness, local undo, IME and admission. Reuse the body view and defer transitions through compositions and pending saves.
- Test recovery from disconnect, dead service, epoch change and revoked access. Preserve revision and draft across transitions.
- Exercise simultaneous editing, agent writes, attribution, title and existing document tools with real processes. Verify desktop production renderer and route chunks.
- Run make check against an isolated PostgreSQL 17 database and record all eighteen outcomes, failures and cleanup.

## Verification

Run both existing phase suites on the merged tree before implementation. Keep solo e2e tests running with collaboration disabled. Enable the sidecar only for live cases, control its process from the harness, and check bound ports before running Playwright. Compare route manifests against phase 2. Clean only outputs and resources created by this run.
