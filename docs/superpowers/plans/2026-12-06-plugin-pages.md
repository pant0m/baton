# Plugin Pages Implementation Plan

**Goal** — Let an installed plugin publish read-only workspace and project pages using data that the viewer can access.

**Architecture** — Validate the versioned manifest at the plugin service boundary and store it with the plugin. Share saved-view filters and the issue count query between statistics and saved views. Serialize bounded data writes with the plugin row lock. Use Zod at the client boundary and render blocks independently with existing components.

**Spec** — `docs/superpowers/specs/2026-12-06-plugin-pages-design.md`, sections 4–5 and the approved choices in section 8.

### Task 1 — Manifest, installation and discovery

- Test field errors, limits, template and Git previews, and reconfirmation when page content changes.
- Add migration 102, plugin manifest validation, transactional persistence, enabled-page discovery and an issue statistics template.

### Task 2 — Visible issue statistics

- Test counts and grouping for members, guests, private projects and multi-valued dimensions.
- Reuse the saved-view parser and existing count predicates. Add the custom-property value map to saved-view filters and apply it in the issue list and statistics.

### Task 3 — Scoped plugin data

- Test run bindings, personal token writes, visibility, quotas, replacement and uninstall.
- Store a JSON object or array of objects under a workspace or project key. Check credentials, plugin state and quota inside the write transaction. Add a CLI command and MCP tool using the existing API client.

### Task 4 — Client parsing, navigation and rendering

- Test known, malformed and future blocks, isolated load failures and page discovery.
- Register the workspace route on web and desktop, append project tabs, reuse the table and charts, and show page and source previews for installation and sync. Keep the renderer out of unrelated route bundles.

### Task 5 — Documentation and verification

- Document the JSON format, quotas, authorization and endpoints in both READMEs and the architecture guide.
- Exercise installation, real issue data, authenticated run writes, project scoping, disabled pages and guest access in Playwright. Run package tests, type checking, lint, repository lint rules, migrations and the document bundle checks.
