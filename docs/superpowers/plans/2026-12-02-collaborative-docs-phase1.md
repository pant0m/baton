# Collaborative Docs Phase 1 Implementation Plan

**Goal:** Link live documents, coordinate edits without losing text, hold agent discussions on the document and retain attributable history.

**Architecture:** PostgreSQL remains authoritative. Serialize edits on the document row. Store complete immutable revision snapshots with block metadata and history group membership. Reuse chat sessions and run finalization for discussion replies. Resolve visibility from the triggering member.

**Tech stack:** Go, PostgreSQL 17, sqlc, React, Zod, Markdown.

**Spec:** docs/superpowers/specs/2026-12-02-collaborative-docs-design.md §§1.1, 4.0–4.4.1, 5–7.

## Global Constraints

Follow AGENTS.md, append migrations without foreign keys, use fake agent processes and a private temporary PostgreSQL server. Preserve raw Markdown and deliverable pins. Use only the approved specification and Baton source. Commit locally, one task per commit.

## Review Focus

Check private visibility before returning conflict payloads, authentic run identity, insert/delete conflicts, repeated blocks, moves, thread deletion during a run, queued replies and retention at the 30-minute and 24-hour boundaries. Existing tests asserting shared wakeup chats, self notifications, owner bypass of private document membership, fixed MCP tool lists or stale same-block wire errors must change to the newly specified results. Update the old overwrite-button test because retrying an entire draft against a newer revision could discard independent edits. The form now keeps a copy of the draft while the member reconciles it against the latest content.

## File Structure and Tasks

### Task 1 — Document visibility
**Files:** server/internal/service/{doc,actor,project,doc_visibility_test}.go and server/internal/handler/docs.go.
**Interface:** visible document read/lock and project placement checks, member-only deletion.
- [x] Test private reads, writes, comments, history, hidden destinations and agent archive/delete first. Run red, implement, verify and commit.

### Task 2 — Markdown blocks and merge
**Files:** server/internal/docmerge/{blocks,merge,merge_test}.go and testdata/cases.json under that package.
**Interface:** split into losslessly joinable strings, merge base/current/submission or refuse overlap.
- [x] Write language-neutral fixtures for blocks, inserts, edits, deletes and conflicts. Run red, implement, verify and commit.

### Task 3 — Writes and revision metadata
**Files:** server/internal/service/{doc,doc_history,doc_history_test}.go, server/internal/handler/docs.go, server/pkg/db/queries/docs.sql, server/migrations/058_doc_history.{up,down}.sql and sqlc outputs.
**Interface:** POST edit, GET individual revision, grouped history, block_authors, source run ID; same PATCH for member and agent merge.
- [x] Test quote cardinality, atomic conflict, grouping, pruning, pinned revisions, moved blocks, restoration and history backfill. Run red, implement, verify and commit.

### Task 4 — Document references
**Files:** server/internal/service/{mention,run_claim,chat,doc_mention_test}.go, server/internal/daemon/prompt.go, packages/views/shared/{markdown,mention-highlight,unified-composer-popover}.tsx and corresponding core schemas/catalog.
**Interface:** mention://doc/UUID, current visibility-filtered metadata, run context with read command.
- [x] Test validation, redaction, context, menus and same-workspace pasted links. Run red, implement, verify and commit.

### Task 5 — Discussion delivery
**Files:** server/internal/service/{doc,chat,run_finish,search,inbox,doc_discussion_test}.go, server/pkg/db/queries/{docs,chats,search}.sql, server/migrations/059_doc_discussions.{up,down}.sql and sqlc outputs.
**Interface:** thread root × agent carrier, one queued run per request, terminal reply, participant notification with mention priority.
- [x] Test routing, legacy agent ID, privacy, queueing, failures, root operations and deduplication first. Implement, verify and commit.

### Task 6 — Agent and member clients
**Files:** server/internal/cli/{doc,doc_test,mcp}.go, packages/core/docs/{schema,queries,mutations}.ts, packages/views/docs/{doc-inspector-pane,doc-dialogs,docs-page,docs.test}.tsx, packages/views/i18n/catalog and docs/architecture/design.md.
**Interface:** CLI and MCP edit/history/search/comment, threaded discussion composer, grouped history with source links, preserved edit form and draft on conflict.
- [x] Test client requests, version mismatch guidance and page flows first. Implement, verify and commit.

### Task 7 — Full verification
- [x] Check 28119/23039, run one make check against isolated PostgreSQL 17, fix failures, record results and remove test container.

## Verification record

The full `make check` passed on implementation commit `97e8b88` with PostgreSQL 17 on port 63317 and one Playwright worker. The database container was removed after verification.

| Check | Result |
| --- | --- |
| Go with the race detector | 37 packages passed, 17 packages contained no tests |
| Type checking and lint | 5 workspace tasks passed in each stage, E2E TypeScript and lint passed |
| Frontend and tooling tests | Core 1,180, views 899, web 6, desktop 21, lint rules 196, fake CLIs 7. All 2,309 passed |
| Production build | 2 tasks passed |
| Playwright | 88 of 88 passed in 4.1 minutes |

`TestMarkdownFixtures` reads 10 lossless split cases and 8 three-way merge cases from the shared JSON fixture. The targeted Go acceptance run passed 20 named tests. The additional permanent-pin regression `TestDeliverablePinSurvivesDeletionOfTheDeliverable` passed with the race detector.

Two checks used temporary copies of the parent commit. Its daemon decoded a discussion claim produced by the new server and delivered the command and upgrade instructions in its prompt. Its migrator created a schema-057 database containing historical member and agent revisions and a deliverable reference. Upgrading the database through migration 061 reconstructed the authors and permanent pin. A second upgrade preserved the results.

The first gate exposed an unused SQL query, the old MCP tool count and two obsolete document visibility assertions. A later gate found a full-string assertion for the previous daemon permissions prompt. All four behaviors were corrected or updated and passed the final gate. A separate daemon package run timed out once in `TestDaemonRunLifecycle/usage_rejected`. This test passed three subsequent targeted repetitions and the full gate.

### 生产升级与回退

升级前备份数据库并验证备份可恢复。暂停旧服务、执行端及协同服务的写入，执行 `migrate up`。058–063 的迁移文件全部提交后可启动新版。058 以短事务添加历史列。059 在单独事务内回填讨论关系并建索引，回填期间不再持有添加 chats 列的排他锁。059 与 062 的普通索引允许查询、阻塞对应表的写入。062 的 GIN 构建读取全部历史正文。迁移器每个文件和版本记录共用一个事务，不支持 CREATE INDEX CONCURRENTLY。060 添加交付版本固定标记，061 在独立事务中回填固定标记，并为待处理修订建立索引。058–063 的升级和回退脚本设锁等待上限 3 秒、单条语句上限 30 秒。超时后该文件回滚，已提交版本保留。维持写入暂停，查明阻塞或数据量原因后重试。生产规模超过此窗口时需单独安排维护。

迁移文件完成后的历史元数据按每批最多 128 条修订提交。待处理数量会写入日志。锁等待超过 3 秒或语句超过 30 秒时，当前批次回滚；重新运行 `migrate up` 会从已提交的进度继续。新版服务可在此期间提供读取，并可写入历史已就绪的文档。正在回填的文档写入返回 503，请稍后重试。回退 061 会丢失已删除交付物留下的永久修订固定标记；完整回退依赖升级前的备份。

回退 059 会删除讨论承载对话及对应的消息、运行、令牌、输入、事件、用量和会话等记录，保留普通聊天和文档评论。评论已经扁平化到根讨论，无法重建原嵌套关系。恢复完整升级前状态需要还原备份。回退应在写入暂停期间执行。
