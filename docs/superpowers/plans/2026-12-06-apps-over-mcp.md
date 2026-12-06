# Apps over MCP implementation plan

**Goal**  
Give workspace members a personal connection to remote MCP apps and let agent managers choose the account used by a run.

**Architecture**  
The existing workspace MCP server is the app. The server resolves credentials at claim time and the executor connects to the provider. Workspace data keys protect stored credentials. The authenticated member owns the OAuth state and decides whether another member's executor can receive an access token.

**Spec**  
See [the approved design](../specs/2026-12-06-apps-over-mcp-design.md). Initial catalog providers require both official documentation and working public discovery metadata.

### Task 1. Encrypt existing MCP credentials

- [x] Cover a populated upgrade, credential rotation, write-only projections and enabled execution layers.
- [x] Migrate shared and private MCP environment values and headers, and team OAuth credentials. Use the deployment's original login secret to read legacy credentials. Run the data conversion and schema change in the same migration transaction.
- [x] Serialize secret writes with rotation and keep decryption inside the service or migration boundary.

### Task 2. Add remote apps and accounts

- [x] Test catalog discovery, registration and manual setup with a local OAuth fixture.
- [x] Extend the MCP server, grant and authorization state. Add one personal connection per workspace, server and member.
- [x] Recheck membership and scope on callback. Include personal credentials in rotation and delete them when a member departs or an app is removed.

### Task 3. Resolve run grants

- [x] Cover team, personal, missing connection, executor ownership, shared machines and member-created schedules.
- [x] Resolve the grant against the triggering member and the claiming runtime. Add a contextual explanation and a targeted inbox link for omitted member apps.
- [x] Verify credential selection with a fake executor and provider. Keep refresh tokens on the server.

### Task 4. Expose applications to members

- [x] Add typed API projections, permission-aware actions, grant scope selection and a team navigation entry.
- [x] Reuse the existing MCP form for custom servers. Lazy-load dialogs and show affected agents before disconnection or removal.
- [x] Test member and administrator interactions and invalid API data. Expose applicable chief-of-staff operations with the same authorization checks.

### Task 5. Verify and document

- [x] Update the architecture, lock sequences and both READMEs. Record the provider discovery evidence.
- [x] Run package tests, migration tests, race checks, type checking, lint rules, the apps end-to-end flow and the document bundle budget.


### Catalog evidence (checked 2026-12-06)

Each entry's endpoint appears on the vendor's own documentation page. Its protected-resource metadata returned HTTP 200 without credentials, its `resource` equals the catalog URL, and the authorization server metadata names the same issuer and supports S256. Entries without a registration endpoint need a client registered by an administrator.

| Entry | Documentation | Endpoint | Dynamic registration |
| --- | --- | --- | --- |
| Asana | developers.asana.com/docs/using-asanas-mcp-server | `https://mcp.asana.com/v2/mcp` | No |
| Linear | linear.app/docs/mcp | `https://mcp.linear.app/mcp` | Yes |
| Neon | neon.com/docs/ai/neon-mcp-server | `https://mcp.neon.tech/mcp` | Yes |
| Notion | developers.notion.com/docs/get-started-with-mcp | `https://mcp.notion.com/mcp` | Yes |
| Sentry | docs.sentry.io/product/sentry-mcp | `https://mcp.sentry.dev/mcp` | Yes |
| Stripe | docs.stripe.com/mcp | `https://mcp.stripe.com` | Yes |
| Supabase | supabase.com/docs/guides/getting-started/mcp | `https://mcp.supabase.com/mcp` | Yes |
| Vercel | vercel.com/docs/mcp/vercel-mcp | `https://mcp.vercel.com/` | Yes |

The check did not register clients with these providers.
