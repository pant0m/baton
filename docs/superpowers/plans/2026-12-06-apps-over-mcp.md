# Apps over MCP implementation plan

**Goal**  
Give workspace members a personal connection to remote MCP apps and let agent managers choose the account used by a run.

**Architecture**  
The existing workspace MCP server is the app. The server resolves credentials at claim time and the executor connects to the provider. Workspace data keys protect stored credentials. The authenticated member owns the OAuth state and decides whether another member's executor can receive an access token.

**Spec**  
See [the approved design](../specs/2026-12-06-apps-over-mcp-design.md). Initial catalog providers require both official documentation and working public discovery metadata.

### Task 1. Encrypt existing MCP credentials

- [ ] Cover a populated upgrade, credential rotation, write-only projections and enabled execution layers.
- [ ] Migrate shared and private MCP environment values and headers, and team OAuth credentials. Use the deployment's original login secret to read legacy credentials. Run the data conversion and schema change in the same migration transaction.
- [ ] Serialize secret writes with rotation and keep decryption inside the service or migration boundary.

### Task 2. Add remote apps and accounts

- [ ] Test catalog discovery, registration and manual setup with a local OAuth fixture.
- [ ] Extend the MCP server, grant and authorization state. Add one personal connection per workspace, server and member.
- [ ] Recheck membership and scope on callback. Include personal credentials in rotation and delete them when a member departs or an app is removed.

### Task 3. Resolve run grants

- [ ] Cover team, personal, missing connection, executor ownership, shared machines and member-created schedules.
- [ ] Resolve the grant against the triggering member and the claiming runtime. Add a contextual explanation and a targeted inbox link for omitted member apps.
- [ ] Verify credential selection with a fake executor and provider. Keep refresh tokens on the server.

### Task 4. Expose applications to members

- [ ] Add typed API projections, permission-aware actions, grant scope selection and a team navigation entry.
- [ ] Reuse the existing MCP form for custom servers. Lazy-load dialogs and show affected agents before disconnection or removal.
- [ ] Test member and administrator interactions and invalid API data. Expose applicable chief-of-staff operations with the same authorization checks.

### Task 5. Verify and document

- [ ] Update the architecture, lock sequences and both READMEs. Record the provider discovery evidence.
- [ ] Run package tests, migration tests, race checks, type checking, lint rules, the apps end-to-end flow and the document bundle budget.
