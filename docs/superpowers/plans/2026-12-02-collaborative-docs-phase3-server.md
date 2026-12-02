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

- [x] Storage and private API. Add revision-bound snapshots, epoch initialization, authorization and atomic contributor-aware saves under server/migrations, server/pkg/db and server/internal.
- [x] Public tickets and WebSocket proxy. Reuse doc visibility, strip credentials and restrict upstream path.
- [x] Live document service under apps/collab. Test ticket expiry, structural edits, concurrent saves, awareness and capacity with headless clients.
- [x] API synchronization. Flush pending typing before operations and reconcile committed changes with live state. Check stale restore.
- [x] Deployment and release. Bundle service, add private Compose service, local command, checksum and upgrade instructions.
- [x] Verify the thirteen requested cases against the real processes and isolated database, then run Go race, lint, typecheck and touched JavaScript suites.

## Verification Record

### Browser contract for phase 3 UI

- Use the existing authenticated API client to POST `/api/docs/{id}/collab-ticket` in the current workspace. Cookie requests include `X-CSRF-Token`. A member PAT also works. A hidden project document returns 404. When `enabled` is false, continue solo editing. Successful responses contain `enabled: true`, `ticket`, `epoch` (UUID), and `expires_at` (Unix seconds).
- Connect a dedicated Hocuspocus provider (tested with 4.9.0) to `wss://<API host>/api/collab`, or `ws://` for local HTTP. Document name is exactly `<lowercase doc UUID>/<lowercase epoch UUID>`. Keep the ticket out of the URL. Supply it through the provider's asynchronous `token` callback. Use the ticket endpoint again on renewal. The server requests a replacement 60 seconds before the five-minute expiry. Readiness is the provider's synchronization event.
- Start with an empty `Y.Doc` and bind the editor to `doc.getXmlFragment("body")`. Go stores the title separately. A reconnect to the same epoch can reuse the existing Y.Doc. On `stale_epoch`, retain the local Markdown draft and its original base, destroy the old provider and Y.Doc, obtain a new grant and synchronize a fresh Y.Doc. Use the retained draft for reconciliation of input that had not reached the server.
- Clients may set `cursor`, including the relative anchor and head used by the Yjs cursor binding. The sidecar replaces all identity fields with `user: {type, id, name, avatar}` from the ticket. Derive color locally from the actor ID. Temporary agent presence uses the same user shape, with `type: "agent"`, and lasts three seconds. A client gets one awareness identity per socket. Only the relative anchor and head are relayed. The normalized state is capped at 2 KiB, enough for the two Yjs IDs per position and the server-issued display identity.
- Read `reason` in the `onAuthenticationFailed({reason})` callback on join, and `event.reason` in `onClose({event})` on an established connection. The stable reasons are `rejected`, `ticket_expired`, `stale_epoch`, `visitor_limit`, `workspace_limit` and `document_limit`. Hocuspocus 4 delivers a logical document close with code 1000 and the application reason. Use the reason to choose the UI state. A transport frame over 8 MiB closes the physical WebSocket with code 1009. When Go already knows the Markdown exceeds the live limit, the ticket response is simply `{"enabled":false}`.
- Losing workspace membership or document visibility closes the affected provider with `rejected`. Archiving or deleting the document closes all its providers. An archived document returns `enabled: false` for a visible member. Keep unsent local text available for copying on disconnect.
- If a save is permanently refused, the provider closes with `rejected`. Retain the local text and epoch. A member with current read access can retrieve the retained Markdown by listing GET `/api/docs/{id}/recovered-drafts` and reading GET `/api/docs/{id}/recovered-drafts/{draft-id}` (the original epoch also works) for explicit review and restoration. The provider wire format is unchanged.
- An established connection also receives `document_limit` when its edit would exceed 2 MiB of UTF-8 Markdown, 8 MiB of encoded Yjs state, or the 32 MiB recovery checkpoint budget. The update is refused before broadcast. Stop reconnecting that draft automatically, keep its local Markdown for copying or shortening, and display “文档过大”. Rejoin with a fresh provider and document.
- History entries can include `contributors: [{type, id}, ...]`. Block author IDs remain in `block_authors`, in stored Markdown block order. The shared core parser preserves the contributor list.

### Operations

| Process | Setting | Value or default |
| --- | --- | --- |
| Go | BATON_COLLAB_URL, BATON_COLLAB_SECRET | Both required to enable live collaboration. Generate the shared secret (at least 32 bytes) with `openssl rand -hex 32`. URL is the private HTTP(S) origin of Node. |
| Go | BATON_COLLAB_INTERNAL_ADDR | 127.0.0.1:8082 locally. Production Compose example uses 0.0.0.0:8082 inside its private network. |
| Node | BATON_COLLAB_INTERNAL_URL, BATON_COLLAB_SECRET | Required private Go origin and identical shared secret. |
| Node | BATON_COLLAB_HOST, BATON_COLLAB_PORT | 127.0.0.1 and 8081 locally. Compose listens inside its network and publishes no port. |
| Node | BATON_COLLAB_STATE_DIR | .baton-collab under the working directory. Production mounts the baton_collab_state volume at /app/state. Keep this directory through restarts. |
| Node | BATON_COLLAB_MAX_CONNECTIONS, BATON_COLLAB_MAX_DOCS | 8 connections per visitor and 128 live documents per workspace. The integration suite lowers these to 2 and 1. |
| Transport | Body and message caps | 2 MiB UTF-8 Markdown, 8 MiB per WebSocket message. |

Run one sidecar per Go deployment. Markdown and history are authoritative in PostgreSQL. The private state directory holds an atomic Yjs checkpoint and the pending writers between database saves. An acknowledged keystroke can therefore survive SIGKILL without an online browser. Boot replays pending work, and an authenticated read or join retries if the private Go listener was unavailable during boot. The 5-second debounce, 30-second deadline, last disconnect, SIGTERM, demand flushes and API writes all use one per-document queue.

API mutations use a request-scoped, one-shot callback on the private Go listener. Node flushes pending input, calls the authenticated mutation, and structurally reconciles the committed revision. The callback closes over the original Go principal, including agent run provenance. The same once-only operation supplies direct fallback if Node fails, including when Node lost the response after Go already committed.

### Acceptance evidence

The Go harness `TestLiveDocumentProcesses` seeds a migrated PostgreSQL database, starts a real Go server and launches the Node bundle with headless Hocuspocus providers. All test listeners use ephemeral loopback ports. The fake claimed run provides a real API run token without launching an agent CLI.

| Requested case | Automated evidence |
| --- | --- |
| 1. Concurrent paragraph and character edits | simultaneous paragraph and character edits converge and persist |
| 2. Agent write and independent revision | agent patch preserves block identity and follows typing in its own revision |
| 3. Per-block attribution and history participants | block authors and contributors match separate writers |
| 4. Kill, direct write and restart | SIGKILL and direct API write recover pending edits exactly once<br>cold API read retries a checkpoint when Go was unavailable at restart |
| 5. Stale connected client | stale epoch is refused and a fresh document synchronizes once (invalidates the actual saved PostgreSQL state) |
| 6. Disabled settings and access check | TestCollabRequiresBothSettings<br>TestDocTicketDisabledAfterAccessCheck<br>existing Go doc suites |
| 7. Invalid signatures, expiry, renewal and removal | bad signature, wrong document and expired ticket are refused<br>a renewed ticket keeps the same connection past its initial expiry<br>unrenewable ticket disconnects at expiry<br>removed member loses presence and access |
| 8. Private project membership | private project denies ticket to a workspace outsider |
| 9. Private interface isolation | private listener authenticates and public listener has no internal routes<br>TestCollabProxyForwardsOnlyWebSocketHandshake |
| 10. Read includes unsaved typing | doc get flushes pending typing and stale restore refuses |
| 11. Stale restore refused | doc get flushes pending typing and stale restore refuses<br>API update and restore are visible on the live connection |
| 12. Size and admission limits | size, visitor and workspace limits are distinguishable<br>the WebSocket transport closes messages over eight MiB |
| 13. Open without edit | opening without editing creates no revision |

Additional tests cover both save deadlines, last disconnect, SIGTERM, ticket-derived presence, an upstream failure after the mutation already committed, stale optimistic saves, formatting-preserving structural inserts, Markdown block indices with empty editor paragraphs, moved-block authors and single-writer history grouping.

The migration guard requires a continuous sequence. This checkout ended at 062, so the new migration is 063. Check the final phase 2 migration number at integration. Shared editor files stayed in their phase 2 state. The Node-specific Yjs binding, structural patch, Markdown offset correspondence and conflict-preserving recovery are in apps/collab/src/body.ts.

### Verification commands and results

The only PostgreSQL instance used by Go tests was the disposable PostgreSQL 17 container `baton-collab-p3-server` on loopback port 61629. Every Go test inherited `BATON_TEST_DATABASE_URL` pointing there. The toolchain was Go 1.27.3, Node 24.22.2 and pnpm 10.28.2. No real agent CLI or Playwright suite was run.

| Command | Result |
| --- | --- |
| `pnpm install` and `make sqlc` | Workspace dependencies installed. sqlc regenerated the production queries and models. |
| `pnpm typecheck` | All seven Turbo tasks and the additional root TypeScript invocation passed. |
| `pnpm lint` and `pnpm test:lint-rules` | All seven lint tasks, root ESLint and 196 lint-rule tests passed. |
| `pnpm --filter @baton/core test` | 1,180 tests across 73 files passed. |
| `pnpm --filter @baton/collab test` | Six unit tests passed. This invocation skips the 20 real-process cases until the Go fixture supplies the isolated database and credentials. |
| `pnpm --filter @baton/collab build` followed by `cd server && go build -race -o bin/collab-test-server ./cmd/server` | Standalone Node bundle and race-instrumented Go server built. |
| From server, `BATON_COLLAB_TEST_SERVER="$PWD/bin/collab-test-server" go test -race -v -count=1 ./internal/handler -run '^TestLiveDocumentProcesses$'` | All 20 headless integration cases passed against both real processes. The 30-second deadline was exercised with continuous input. |
| From server, `BATON_COLLAB_TEST_SERVER="$PWD/bin/collab-test-server" go test -race -p 1 -timeout 25m ./...` | The final full race gate passed. All 37 packages with tests passed and 17 additional packages had no test files. |
| `docker compose -f deploy/docker-compose.prod.yml --profile collab config --quiet` | Compose rendered. The rendered collab service selects the collab target and has no published ports. |
| `GOMAXPROCS=2 GOFLAGS=-p=2 make release-dist` followed by `cd dist/release && shasum -a 256 -c SHA256SUMS` | Six platform archives, six standalone CLIs and one Node bundle built. All 13 checksums matched. The verified baton-collab.cjs SHA-256 was `801afe6e1729e56e18f5c59332f152965e01eec73d79483068db389438138516`. |

The first uncached parallel `go test -race -count=1 ./...` run timed out in TestDaemonRPCSteerLifecycleWSHeartbeatDedupAndFinalText, TestDaemonBrowseFIFOAndShutdown, and TestSquadArchiveSerializesWithWorkflowUpdate/workflow_update_wins. The two daemon tests passed together on a targeted race rerun. A subsequent serial run passed the squad test and timed out in TestDaemonRunLifecycle/HTTP_cancel_while_waiting. These tests exercise the existing daemon and workflow paths. A five-second integration timeout was also observed once during the concurrent gate. The final process harness allows 15 seconds for ordinary cases and separately bounds the 30-second timer case. All packages passed in the final serial run. The frame-limit test once observed 1006 through the Go proxy. After fixing the close handshake, it verified 1009 eight times consecutively, and the full 20-case process suite passed.

The UI integration, desktop and two-browser interaction, production image startup, and sustained throughput with 128 near-limit documents remain outside this verification. Only edits received by Node are available in its durable checkpoint. The UI must retain any draft still local to the browser on fallback.

The dedicated container and its anonymous volume were removed after the gate. Temporary binaries, local build artifacts, test logs and installed workspace dependencies were cleaned from this worktree.
