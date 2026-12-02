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
- [x] Test shared Go fixtures and rich nested round trips first, verify in Node, commit.

### Task 2 — Autosave
**Files:** packages/views/docs/document-session and tests.
**Interface:** debounced revision writes, ordered acknowledgement, composition guard, latest content and retained conflict draft.
- [x] Test timing, clean remote refresh, merge, overlap and edits during a pending request. Implement and commit.

### Task 3 — Rich document and simplified workspace
**Files:** packages/views/docs, packages/views/i18n/catalog, shared reader components, docs/architecture/design.md.
**Interface:** directly editable title/body, three header controls, contextual discussions, responsive outline, insert and mention menus, image upload and preview, block author runs.
- [x] Update page tests first. Exercise interactions and per-person preferences, implement and commit.

### Task 4 — Full verification
- [x] Measure large-document input in Chromium, inspect production chunks, run both fixture suites and full make check on isolated services. Record results and remove temporary PostgreSQL.

## Verification record

验证的代码提交为 `d434d91`，基线为 `feat/collab-docs-phase1` 的 `828b0bd`。Node v24.22.2、Go 1.27.3、PostgreSQL 17。新增编辑器直接依赖在本地安装包的许可证字段均为 MIT，其中 Tiptap 为 3.35.1。

### 验收用例

下列测试的实现位于 `packages/editor/editor.test.ts`、`packages/views/docs/*.test.*`、`e2e/document-editor.spec.ts`、`e2e/v100-five-phases-walkthrough.spec.ts` 和 `server/internal/{docmerge,service}`。

| 编号 | 测试名称 | 验证内容 |
| --- | --- | --- |
| 1 | `keeps nested rich content and untouched source when another paragraph changes`；`Rich DocsPage supports tree move cycle guard, outline jump, inline @Agent comment receipt, detached quote badge, 409 conflict draft preservation, and rollback` | 覆盖各内容类型、嵌套结构与七类提及，移除原文缓存后重新编码仍得到相同结构，打开页面发出的 PATCH 为零。 |
| 2 | `keeps nested rich content and untouched source when another paragraph changes` | 改末段后，与预期全文逐字比较，内嵌 HTML 和 Mermaid 源码均保留。 |
| 3 | `opens clean, debounces for 1500 ms and pauses saves and refreshes during composition`；`Chromium composition defers autosave and concurrent refresh` | 虚拟时钟校验 1.5 秒，真实浏览器组词期间零写入，提交时只出现一次中文文本，之后一次 PATCH。 |
| 4 | `document page save merges independent blocks from its opening revision`；`Phase 2 UI Walkthrough (Modules 6-7)`；`Rich DocsPage supports tree move cycle guard…`；`keeps edits typed while an acknowledgement is pending and recovers a conflicting draft` | 不同块合并，冲突时停止写入，载入最新后保留标题上方的草稿，冲突提示显示更新者；已发请求期间继续输入也能保留。 |
| 5 | `large rich document opens, accepts typing and refreshes a clean body` | 收到其他写入的事件后，干净正文原地刷新。 |
| 6 | `the document menu copies its canonical link, archives and confirms deletion`；`Rich DocsPage supports tree move cycle guard…`；`the last editor and relative time open document history`；`Phase 2 UI Walkthrough (Modules 6-7)` | 右上仅三项，五个菜单操作、树的唯一创建入口、历史、回滚、大纲跳转均可用；两标题无大纲，三标题宽窗显示，窄窗隐藏。 |
| 7 | `slash commands insert rich blocks and the body menu inserts seven kinds of mention`；`rich previews, workspace chips, image paste and drop survive save and reload`；`TestDocumentBodyMentionsCreateNoInboxItemOrRun` | 插入各块和七类小标签，图片走文件选择器，保存正文提及产生零通知、零运行。 |
| 8 | `rich previews, workspace chips, image paste and drop survive save and reload` | 粘贴图片、拖入图片、从插入菜单选图片均上传；本工作区文档与任务链接变成小标签。 |
| 9 | 同上；`TestOrphanSweepRemovesOnlyOldUnbound` | 真实 Mermaid SVG、沙箱 iframe、附件图像与下载链接，重载后验证；清理上传时保留历史版本引用。 |
| 10 | `selection comments highlight rich text and detach after deletion`；`anchors the selected occurrence of repeated marked text`；`highlights a discussion selection spanning a mention and a hard break` | 选区发起讨论、高亮可点击、重复引用靠上下文定位，可跨提及与换行，删除原文后讨论保留。 |
| 11 | `author avatars follow block runs and preserve the member preference`；`suppresses single-author and mismatched block metadata`；`TestDocumentEditsHistoryAndBlockAuthors` | 成员和智能体连续块分组，悬停姓名及时间，增删移动、单作者隐藏与个人开关。 |
| 12 | `shared document fixtures`；`TestMarkdownFixtures`；`assigns a stable cursor colour` | 同一个 JSON 中的 13 组分块和 8 组合并均通过 Go 和 TypeScript。Node 直接导入包并在无 DOM 环境验证相同用例。 |
| 13 | `large rich document opens, accepts typing and refreshes a clean body` | 生产版 Chromium，200,251 字节，含表格和代码；分别测量导航至编辑器可见、插入至文字可见，最终门禁分别为 828 ms 和 13 ms；另核对服务端完整正文和版本。 |

桌面生产构建另有 `the production desktop renderer opens the document editor and autosaves through the bridge origin`，在 Chromium 中加载实际 Vite 渲染器，登录、编辑并核对服务器第 2 版。

### 构建与实现选择

- 以同版本 Node/pnpm 独立构建一期提交，用每个 Next 页面客户端引用清单与 `rootMainFiles` 去重求和。收件箱、任务和对话的首屏 JS 从 2,642,383 降至 2,632,244 字节。编辑器块 `2a_j597cbhzl5.js` 为 491,099 字节，32 份首屏清单中的命中数为 0，所有路由首屏 JS 均未增加。桌面主入口 gzip 从 642.96 kB 降到 638.82 kB，单独的文档工作区块 gzip 为 160.12 kB。
- 以 Go 顶层块为作者和合并的单位，整个列表、引用或表格对应一个编辑器顶层节点。参考定义和脚注等边界无法直接对应时，按源块保留原文节点。空文档使用一个可输入的空段落，对应零个源块。作者数组与源块数不符时隐藏标记，内容相同的重复块按出现顺序匹配。第三期可直接导入 `schema`、`extensions`、`decode`、`encode`、`splitBlocks`、`merge` 和 `authorColor`。
- 原样复用未改块的 Markdown，改动块才编码，连续列表必要时调整外层列表标记。无法表示的语法和空标签链接保留源码；日期标签沿用工作区现有的相对时间，头像悬停显示具体时间。
- 大纲以三个标题、1280 CSS 像素宽为阈值；打开讨论或历史时共用同一个侧栏。作者开关使用当前设备上的成员 ID 存储。冲突草稿可在本次页面会话内切换文档后找回，离开页面时有未保存提示。
- 迁移 062 索引不可变历史正文中的附件引用，阻止孤儿清理删除仍能从历史恢复的文档图片。
- Chromium 的输入法组合事件和桌面生产渲染器均有自动化验证。未人工操作系统输入法候选窗，未启动完整 Electron 原生窗口或真实智能体 CLI。大文档时间是本机本次采样，不是跨硬件性能保证。

### 完整门禁

`env -u NO_COLOR BATON_E2E_SERVER_PORT=28119 BATON_E2E_WEB_PORT=23039 make check` 退出码为 0。使用 `MAKEFLAGS=-e`，使本次导出的数据库连接优先于仓库的本地开发配置。Go 测试使用独立 PostgreSQL 17 的 `127.0.0.1:54433/baton_test`，E2E 使用同一容器里的 `baton_e2e`。所有端到端运行串行，测试结束后已删除容器及所属匿名卷，28119、23039、54433 均已释放。

| 检查 | 结果 |
| --- | --- |
| Go `go test -race ./...` | 37 个有测试的包通过，17 个包无测试文件 |
| TypeScript / ESLint | 各 6/6 个工作区任务通过，E2E 的类型与 lint 检查通过 |
| 包测试 | core 1180、views 909、editor 27、web 6、desktop 21；合计 2143，通过 |
| 工具测试 | 依赖边界 202、伪 CLI 7；合计 209，通过 |
| 生产构建 | Web、桌面 2/2，通过 |
| Playwright | 1 个 worker，93/93，通过，4.7 分钟 |

此前完整门禁的 E2E 结果依次为 90/92、89/93、92/93。第一轮暴露了点击批注和标题选择器问题。第二轮包含测试进程启动、工作区创建、大文档保存提示等待及宽屏菜单点击超时。第三轮只剩宽屏侧栏遮挡历史菜单。修复后用真实浏览器单独确认历史与回滚，再重新跑完整门禁。单项验证中也修正了图片插入测试焦点、附件链接的 Tiptap 渲染入口，以及桌面测试加载生产渲染器的方式。
