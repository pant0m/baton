# Collaborative Docs Phase 2 Implementation Plan

**Goal:** Edit the current document immediately, save without interrupting typing and see who wrote each block.

**Architecture:** Share a browser-independent schema, lossless block codec and merge with the future collaboration service. The document route owns the editor and saves through the existing revision API. Decorations and preferences stay outside Markdown.

**Tech stack:** Tiptap 3, ProseMirror, TypeScript, React, Markdown, PostgreSQL 17.

**Spec:** docs/superpowers/specs/2026-12-02-collaborative-docs-design.md §§1.1, 4.4.1, 4.5.

## Global Constraints

Follow AGENTS.md. Use only Baton and permissively licensed dependencies via the catalog. Use private PostgreSQL, fake CLIs and isolated E2E ports. Commit locally.

## Review Focus

Preserve original source for untouched blocks, including HTML. Check concurrent save acknowledgements, IME and newer query results. Attribute only blocks whose correspondence is known. Keep the editor off unrelated route entry points.

## File Structure and Tasks

### Task 1 — Shared block model and codec
**Files:** packages/editor, catalog, lockfile, package boundary documentation.
**Interface:** Markdown to document and back, split, merge, author colour and top-level block correspondence.
- [ ] Test shared Go fixtures and rich nested round trips first, verify in Node, commit.

### Task 2 — Autosave
**Files:** packages/views/docs/document-session and tests.
**Interface:** debounced revision writes, ordered acknowledgement, composition guard, latest content and retained conflict draft.
- [ ] Test timing, clean remote refresh, merge, overlap and edits during a pending request. Implement and commit.

### Task 3 — Rich document and simplified workspace
**Files:** packages/views/docs, packages/views/i18n/catalog, shared reader components, docs/architecture/design.md.
**Interface:** directly editable title/body, three header controls, contextual discussions, responsive outline, insert and mention menus, image upload and preview, block author runs.
- [ ] Update page tests first. Exercise interactions and per-person preferences, implement and commit.

### Task 4 — Full verification
- [ ] Measure large-document input in Chromium, inspect production chunks, run both fixture suites and full make check on isolated services. Record results and remove temporary PostgreSQL.
