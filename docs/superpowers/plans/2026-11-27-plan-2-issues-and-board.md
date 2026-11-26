# 计划二：项目、任务、工作流、评论、附件、看板、实时推送 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在计划一的基座上做出一块人可以自己用的任务看板：项目、状态库和工作流、任务和子任务、评论讨论串、附件、置顶、活动记录，改动实时推送到打开的页面。这一份里还没有智能体。

**Architecture:** 沿用计划一的分层（`router → middleware → handler → service → sqlc → PostgreSQL`）。状态是按工作区存放的目录数据，不是枚举；工作流是一组有序的步骤。任务在各自状态列内用一个小数位置排序。所有改动在事务提交后发布事件，服务端内存里的一个中心把事件经 WebSocket 推给同一工作区的页面；页面收到后更新或作废查询缓存。附件经一个存储接口落到本地磁盘。

**Tech Stack:** 计划一的全部，加上 gorilla/websocket、`@dnd-kit/core` + `@dnd-kit/sortable`（看板拖拽）、`react-markdown` + `remark-gfm` + `rehype-sanitize`（渲染 Markdown）。

**Spec:** `docs/superpowers/specs/2026-11-26-agent-collab-platform-design.md` 第 4.1 到 4.3、4.6、6 节；`AGENTS.md`；参考行为摘要 `.superpowers/sdd/plan-2-reference-digest.md`（只描述行为，不含任何参考项目的代码）。

**本计划由规划者在用户休息时写成并开始执行，用户尚未过目。** 规划者替用户做的决定标为【规划者定】。

## 范围划分

| 做 | 留给计划三（智能体和执行端） | 第一版不做 |
|---|---|---|
| 项目、仓库资源 | 负责人为智能体或小队、交接给智能体时触发运行 | 标签、自定义属性、自定义视图 |
| 状态库、工作流、成员交接 | 本地目录资源的选择界面（要有在线的执行端） | 工作流模板、表情回应、评论标为已解决 |
| 任务、子任务、活动记录 | 运行记录出现在时间线里 | 文档、收件箱、定时任务、集成 |
| 评论讨论串、成员提及 | 智能体和小队的提及触发 | 归档项目、按负责人或项目分组的看板 |
| 附件（本地磁盘） | | 对象存储、缩略图、附件版本 |
| 置顶、看板、实时推送 | | 多实例间的事件转发 |

数据模型现在就容纳留给计划三的东西：负责人、创建者、交接对象都是"类型加 ID"的一对；工作流步骤保存交接类型、指示、"做完移到哪""不接受退回哪"。计划二的接口对 `agent` 和 `squad` 类型一律回 `400 not_supported_yet`。

## Global Constraints

- 计划一的 Global Constraints 全部继续有效（见 `docs/superpowers/plans/2026-11-26-plan-1-foundation.md`），包括：不复制参考项目的任何代码和文案；不建外键、不用级联；所有业务表带 `workspace_id` 且所有查询按它过滤；`generated` 不手改；迁移只增不改；标识符和注释用英文，面向用户的文案只在 `packages/views/i18n/zh.ts`；包边界；zod 解析；环境变量前缀 `BATON_`；提交不推送。
- 时间判断用注入的时钟（`Deps.Now`）；记录用的时间戳（`created_at`、`updated_at`）由服务写入同一个时钟值，不用数据库的 `now()`，这样测试能断言精确值。
- 处理函数返回自己的响应结构，不直接序列化 `db` 模型。导出的前端类型一律 camelCase。
- 多态引用永远是"类型加 ID"一起读写：`assignee_type` + `assignee_id`、`creator_type` + `creator_id`、`author_type` + `author_id`、`handler_type` + `handler_id`。成员的 ID 是用户 ID。
- 状态和工作流的规则以服务层为准；任务表里只存 `status_key`。"是否结束"看状态的分类，"是否搁置"只看键是否等于 `backlog`。
- 事件只在事务提交之后发布。不做"跳过自己发出的事件"，事件处理必须能安全地执行两次。
- 写接口都走 `RequireUser → RequireCSRF → RequireWorkspace`；用令牌认证的请求同样可用（命令行）。
- 权限：状态库和工作流的增改只有 `owner` 和 `admin`；项目、任务、评论、附件、置顶所有成员可建可改；删除任务、项目只有创建者或 `owner`/`admin`；评论和附件的改删只有作者或 `owner`/`admin`。【规划者定】工作流的创建按文档口径限 `owner`/`admin`。
- 名称类字段统一用计划一的显示名规则（去空白后 1 到 80 个字符，不含控制字符），标题上限 200 个字符，描述和评论正文上限 100,000 个字符。【规划者定】
- 本机 8080、3000、18080 端口被占用；跑端到端测试用 `BATON_E2E_SERVER_PORT=28080`。

## Review Focus

1. 两个请求同时创建任务：编号不重复、不跳号（除非有一方失败），两条都成功。→ Task 4
2. 在同两张卡片之间反复插入直到小数间隔用尽：移动仍然成功，整列被重新编号，相对顺序不变。→ Task 5
3. 把任务设为自己后代的子任务（任意深度的环）：被拒绝，数据不变。→ Task 5
4. 评论或描述在别处被改过之后再提交旧版本：返回冲突，不覆盖。→ Task 4、Task 7
5. 用另一个工作区的附件 ID 去绑定或下载，或绑定到已被删除的评论：被拒绝，且不泄露附件是否存在。→ Task 8

---

### Task 1: 状态库

**Files:**
- Create: `server/migrations/008_issue_statuses.{up,down}.sql`、`server/pkg/db/queries/issue_statuses.sql`
- Create: `server/internal/service/status.go`、`status_key.go`、`status_test.go`、`status_key_test.go`
- Create: `server/internal/handler/statuses.go`、`statuses_test.go`
- Modify: `server/internal/service/workspace.go`（建工作区时播种）、`server/internal/handler/handler.go`

**Interfaces:**
- 表 `issue_statuses`：`id`、`workspace_id`、`key text`、`name text`、`category text`（`unstarted`/`started`/`done`/`closed`）、`color text`、`position int`、`is_builtin bool`、`archived_at timestamptz`、`created_at`、`updated_at`；唯一 `(workspace_id, key)`，未归档的 `(workspace_id, lower(name))` 唯一。
- 迁移同时给已有的每个工作区补上七个内置状态。
- 内置状态（键、分类、组内顺序）：`backlog`、`todo`（unstarted）；`in_progress`、`in_review`、`blocked`（started）；`done`（done）；`cancelled`（closed）。内置状态不能改名、改色、归档。
- `service.DeriveStatusKey(name string, taken func(string) bool) string`：名字转小写，非字母数字的连续字符换成一个下划线，去掉首尾下划线，截到 32 个字符；结果为空时用 `<category>_2` 起编号；与已有键（含已归档的、内置的、四个分类名）冲突时加 `_2`、`_3`……。键创建后永不改变，归档后仍占用。
- `service.StatusService`：`List(ctx, wsID) ([]Status, error)`（按分类固定顺序、组内 `position`，不含已归档）；`Create(ctx, wsID, in{Name, Category, Color})`；`Rename(ctx, wsID, key, name)`；`Recolor`；`Reorder(ctx, wsID, category, keys []string)`（必须恰好是该分类全部未归档的键，否则整体失败）；`Archive(ctx, wsID, key)`（仍被任何任务或任何工作流步骤使用时返回 `ErrStatusInUse`）；`SeedBuiltins(ctx, tx, wsID)`。
- `color` 是 `#RRGGBB`，缺省由分类给默认色。【规划者定】
- 接口（读：成员；写：`owner`/`admin`，否则 `403 forbidden`）：`GET /api/statuses`；`POST /api/statuses {name, category, color?}` → 201；`PATCH /api/statuses/{key} {name?, color?}`；`PUT /api/statuses/order {category, keys}`；`DELETE /api/statuses/{key}`（归档）→ 204 或 `409 status_in_use`。内置状态的写操作 → `409 builtin_status`。

- [ ] **Step 1: 写失败的测试**

```go
// status_key_test.go
func TestDeriveStatusKey(t *testing.T)
// "QA Review"->"qa_review"; "  Ready!! "->"ready"; "测试" in category started -> "started_2";
// "Todo" -> rejected by caller rule (slug equals builtin) ; taken "qa_review" -> "qa_review_2", then "_3";
// 40-char name -> 32 chars, no trailing underscore; "done" and "started" are reserved.

// status_test.go
func TestNewWorkspaceGetsSevenBuiltins(t *testing.T)            // keys, categories and order exactly as specified
func TestMigrationBackfillsExistingWorkspaces(t *testing.T)     // workspace inserted before migration 008 has the seven rows after it
func TestCreateCustomStatus(t *testing.T)                       // key derived, appended at end of its category
func TestNameSluggingOntoBuiltinKeyIsRejected(t *testing.T)     // "In Progress" -> ErrValidation field "name"
func TestDuplicateNameIsRejectedCaseInsensitively(t *testing.T)
func TestRenameKeepsKey(t *testing.T)
func TestBuiltinsAreImmutable(t *testing.T)                     // rename, recolor, archive -> ErrBuiltinStatus
func TestReorderNeedsTheCompleteSet(t *testing.T)               // missing or extra key -> error, order unchanged
func TestArchivedKeyStaysReserved(t *testing.T)                 // archive "qa", create "QA" -> key "qa_2"
func TestStatusesAreWorkspaceScoped(t *testing.T)               // custom status of workspace A invisible and unusable in B

// statuses_test.go
func TestMemberCannotWriteStatuses(t *testing.T)                // 403 on POST/PATCH/PUT/DELETE; GET works
func TestStatusEndpointsShapes(t *testing.T)                    // exact JSON keys: key,name,category,color,position,isBuiltin? -> snake_case on the wire
func TestInvalidColorAndCategoryAre400(t *testing.T)
```

- [ ] **Step 2:** Run `cd server && go test ./internal/service/ ./internal/handler/` — Expected: 编译失败。
- [ ] **Step 3:** 写迁移和查询，`make sqlc`，实现服务、播种、接口。`Archive` 的"是否在用"检查留出两个函数依赖（任务用、工作流用），本任务里它们恒为假，Task 2 和 Task 4 接上。
- [ ] **Step 4:** Run `make test` — Expected: PASS。迁移在开发库上 `make migrate-up`、`make migrate-down`、`make migrate-up` 都成功。
- [ ] **Step 5: Commit** `feat(server): add the workspace status library`

### Task 2: 工作流

**Files:**
- Create: `server/migrations/009_workflows.{up,down}.sql`、`server/pkg/db/queries/workflows.sql`
- Create: `server/internal/service/workflow.go`、`workflow_rules.go`、`workflow_test.go`、`workflow_rules_test.go`
- Create: `server/internal/handler/workflows.go`、`workflows_test.go`
- Modify: `server/internal/service/workspace.go`（建工作区时建 Default）、`status.go`（接上"工作流在用"检查）

**Interfaces:**
- 表 `workflows`：`id`、`workspace_id`、`name`、`description`、`is_default bool`、`created_by uuid`、时间；未删除的 `(workspace_id, lower(name))` 唯一。表 `workflow_steps`：`id`、`workspace_id`、`workflow_id`、`status_key`、`position int`、`handler_type text`（`none`/`member`/`agent`/`squad`）、`handler_id uuid`（`none` 时为空）、`instructions text`、`next_status_key text`、`back_status_key text`；唯一 `(workflow_id, status_key)`。迁移给已有工作区补建 Default。
- Default 工作流：每个工作区恰好一个，名字固定为 `Default`，不能删除、不能改名；它的步骤始终等于该工作区全部未归档的状态，全部 `none`。新建自定义状态时自动加进 Default，归档时自动移出。【规划者定】比"先虚拟后落库"简单，行为上等价于"所有状态可用、不交接"。
- 步骤规则（`workflow_rules.go`，纯函数）：
  - 必须包含 `todo`、`done`、`cancelled`；`backlog`、`blocked` 可选；最多 50 步。
  - 固定位置：有 `backlog` 则它第一，`todo` 紧随其后；结尾依次是 `blocked`（若有）、`done`、`cancelled`。只有中间的步骤可以自由排序。`NormalizeSteps(steps) []Step` 把任意输入排成这个形状。
  - `backlog`、`done`、`cancelled` 的 `handler_type` 必须是 `none`。
  - `next_status_key`、`back_status_key` 若填写必须是本工作流里的步骤，且不等于自身。
  - `DefaultNext(steps, key) (string, bool)`：未填时取看板顺序里的下一步，跳过 `blocked` 和分类为 `closed` 的步骤；分类为 `done` 或 `closed` 的步骤没有默认值。
  - 每个 `status_key` 必须是该工作区未归档的状态。
  - `handler_type` 为 `member` 时 `handler_id` 必须是该工作区的成员；`agent`、`squad` → `ErrNotSupportedYet`。
  - 名称 1 到 64 个字符，说明最长 256，指示最长 8000。
- `service.WorkflowService`：`List`、`Get`、`Create(ctx, wsID, actor, in)`、`Update(ctx, wsID, id, in)`（整体替换名称、说明和步骤；移除的步骤若仍有任务停在上面，需要 Task 11 的迁移参数，本任务里先返回 `ErrStepsInUse`）、`Delete`（Default 或仍被项目使用 → 错误）、`StepsFor(ctx, wsID, workflowID) ([]Step, error)`、`DefaultID(ctx, wsID)`。
- 接口（读：成员；写：`owner`/`admin`）：`GET /api/workflows`、`GET /api/workflows/{id}`、`POST /api/workflows`、`PUT /api/workflows/{id}`、`DELETE /api/workflows/{id}`。步骤在响应里带上解析后的 `effective_next_status_key`。错误码：`validation`（带 `field`）、`not_supported_yet`、`workflow_in_use`、`default_workflow`、`steps_in_use`。

- [ ] **Step 1: 写失败的测试**

```go
// workflow_rules_test.go
func TestNormalizeStepsFixesHeadAndTail(t *testing.T)
// input [done, review, todo, cancelled, backlog, blocked, in_progress] -> [backlog, todo, review, in_progress, blocked, done, cancelled]
func TestRequiredStatuses(t *testing.T)                     // missing todo / done / cancelled -> validation naming the key
func TestNoHandoffOnBacklogDoneCancelled(t *testing.T)
func TestNextAndBackMustBeOtherStepsOfTheWorkflow(t *testing.T)
func TestDefaultNext(t *testing.T)
// [backlog, todo, in_progress, in_review, blocked, done, cancelled]: todo->in_progress, in_progress->in_review,
// in_review->done (skips blocked), blocked->done, done->none, cancelled->none; a custom closed step is skipped.
func TestStepLimit(t *testing.T)                            // 51 steps -> validation

// workflow_test.go
func TestNewWorkspaceHasDefaultWithAllStatuses(t *testing.T)
func TestDefaultTracksStatusLibrary(t *testing.T)           // create custom status -> in Default; archive it -> gone from Default
func TestDefaultCannotBeRenamedDeletedOrGivenHandoffs(t *testing.T)
func TestCreateWorkflowWithMemberHandoff(t *testing.T)      // stored; effective next computed
func TestHandoffToNonMemberIsRejected(t *testing.T)
func TestAgentAndSquadHandlersAreNotSupportedYet(t *testing.T)
func TestUnknownOrArchivedStatusKeyIsRejected(t *testing.T)
func TestDuplicateWorkflowNameIsRejected(t *testing.T)
func TestStatusUsedByAWorkflowCannotBeArchived(t *testing.T)   // ErrStatusInUse (non-default workflow)
func TestWorkflowsAreWorkspaceScoped(t *testing.T)

// workflows_test.go
func TestMemberCannotWriteWorkflows(t *testing.T)
func TestWorkflowResponseShape(t *testing.T)                // exact keys incl. steps[].effective_next_status_key
```

- [ ] **Step 2:** Run tests — Expected: 编译失败。
- [ ] **Step 3:** 实现。
- [ ] **Step 4:** Run `make test`；迁移 up/down/up。
- [ ] **Step 5: Commit** `feat(server): add workflows with ordered handoff steps`

### Task 3: 项目和资源

**Files:**
- Create: `server/migrations/010_projects.{up,down}.sql`、`server/pkg/db/queries/projects.sql`
- Create: `server/internal/service/project.go`、`project_resource.go`、`project_test.go`
- Create: `server/internal/handler/projects.go`、`projects_test.go`
- Modify: `workflow.go`（"被项目使用"检查）

**Interfaces:**
- 表 `projects`：`id`、`workspace_id`、`name`、`icon text`（一个表情或空）、`description text`、`status text`（`planned`/`in_progress`/`paused`/`completed`/`cancelled`，默认 `planned`）、`priority text`（`urgent`/`high`/`medium`/`low`/`none`，默认 `none`）、`lead_type`、`lead_id`、`start_date date`、`target_date date`、`workflow_id uuid`（空表示用 Default）、`creator_type`、`creator_id`、时间。
- 表 `project_resources`：`id`、`workspace_id`、`project_id`、`kind text`（`repository`/`local_directory`）、`ref jsonb`、`label text`、`position int`、`created_by`、时间。`repository` 的 `ref`：`{url, git_ref?}`；`local_directory` 的 `ref`：`{machine_id, path, mode}`，`mode` 为 `in_place` 或 `worktree`。
- 资源规则：`kind` 创建后不可改。仓库地址必须是 `http(s)://` 或 `ssh://` 或 `user@host:path` 形式，最长 2000；`git_ref` 最长 200，不含空白和控制字符。本地目录的 `path` 必须是绝对路径，`machine_id` 非空；一个项目在同一台机器上最多一个本地目录。同一项目里重复的资源（同 `kind` 加同 `url` 或同 `machine_id`+`path`）→ `409 duplicate_resource`。
- `service.ProjectService`：`List`、`Get`、`Create`、`Update`（部分更新；`workflow_id` 不在这里改，见 Task 11）、`Delete`（创建者或 `owner`/`admin`；把项目下的任务的 `project_id` 清空，不删任务；删资源）、资源的 `List/Add/Update/Remove`。`lead` 只接受成员类型（`agent` → `not_supported_yet`）。
- 接口：`GET/POST /api/projects`、`GET/PATCH/DELETE /api/projects/{id}`、`GET/POST /api/projects/{id}/resources`、`PATCH/DELETE /api/projects/{id}/resources/{rid}`。项目响应带 `workflow_id`（空时返回 Default 的 ID 和 `uses_default: true`）。进度字段 `progress` 在 Task 4 加。

- [ ] **Step 1: 写失败的测试**

```go
func TestCreateProjectDefaults(t *testing.T)                 // status planned, priority none, uses_default true, creator recorded
func TestProjectValidation(t *testing.T)                     // empty name, bad status, bad priority, target before start -> field errors
func TestLeadMustBeAMember(t *testing.T)                     // other workspace's user -> validation; agent -> not_supported_yet
func TestUpdateIsPartialAndNullClearsDates(t *testing.T)
func TestDeleteProjectRequiresCreatorOrAdmin(t *testing.T)   // second member of the workspace (role member) -> 403
func TestProjectsAreWorkspaceScoped(t *testing.T)            // get/update/delete of another workspace's project -> 404
func TestAddRepositoryResource(t *testing.T)
func TestRepositoryUrlValidation(t *testing.T)               // "ftp://x", "not a url", 2001 chars -> 400; https, ssh://, git@host:org/repo.git ok
func TestLocalDirectoryRules(t *testing.T)                   // relative path, empty machine, bad mode -> 400; second dir on same machine -> 409
func TestDuplicateResourceIs409(t *testing.T)
func TestResourceKindCannotChange(t *testing.T)
func TestWorkflowUsedByProjectCannotBeDeleted(t *testing.T)  // set via direct query; DELETE /api/workflows/{id} -> 409 workflow_in_use
func TestProjectResponseShape(t *testing.T)
```

- [ ] **Step 2–4:** 失败、实现、`make test`、迁移 up/down/up。
- [ ] **Step 5: Commit** `feat(server): add projects and project resources`

### Task 4: 任务核心

**Files:**
- Create: `server/migrations/011_issues.{up,down}.sql`、`server/pkg/db/queries/issues.sql`
- Create: `server/internal/service/issue.go`、`issue_status.go`、`issue_handoff.go`、`actor.go`、`issue_test.go`、`issue_status_test.go`、`issue_handoff_test.go`
- Create: `server/internal/handler/issues.go`、`issues_test.go`
- Modify: `status.go`（"任务在用"检查）、`project.go`（删除项目时清空、进度）、`workflow.go`

**Interfaces:**
- 迁移：`workspaces` 加 `issue_counter int not null default 0`。表 `issues`：`id`、`workspace_id`、`number int`、`title`、`description text`、`status_key`、`priority`、`assignee_type`、`assignee_id`、`creator_type`、`creator_id`、`project_id`、`parent_id`、`start_date date`、`due_date date`、`position double precision`、`revision int not null default 1`、`created_at`、`updated_at`；唯一 `(workspace_id, number)`；索引 `(workspace_id, status_key, position)`、`(workspace_id, project_id)`、`(workspace_id, parent_id)`。
- `service.Actor{Type string; ID uuid.UUID}`；`ActorFromContext(ctx)` 现在总是 `member`。
- 编号：创建时在同一个事务里把工作区计数器加一并取回，作为 `number`。失败的创建不消耗编号；删除后编号不复用。标识符 `PREFIX-number` 只在展示时拼出；所有 `{issue}` 路径参数既接受 UUID 也接受当前前缀的标识符（大小写不敏感）。
- 创建：`title` 必填（去空白，去掉 NUL，1 到 200）；缺省 `status_key` 为 `todo`，`priority` 为 `none`；新任务放在目标状态列的最上面（该列最小 `position` 减 1024；空列为 0）。带 `parent_id` 而没给 `project_id` 时取父任务的项目（只在创建时取一次）。
- 状态合法性（`issue_status.go`）：任务的"适用工作流"是它所属项目选用的工作流，没有项目或项目未选用时是 Default。**改成另一个状态**时，目标必须是适用工作流里的步骤，否则 `409 status_not_in_workflow`。**保持原状态不变**的写入永远合法，即使该状态已不在工作流里。
- 交接（`issue_handoff.go`，纯函数加一个服务方法）：只在以下两种情况触发，其余一律不触发：
  1. 一次更新把任务改到**不同的**状态，任务有项目，且这次请求**没有同时设置负责人**、**没有同时换项目**；
  2. 创建任务时有项目、**没有指定负责人**，且起始状态的步骤有交接对象。
  触发时：步骤是 `member` 且该成员仍在工作区 → 负责人改为他；交接对象已不存在 → 不交接，任务照常进入状态。计划二里 `agent`/`squad` 步骤不可能存在。没有项目的任务永不交接。
- 更新：`PATCH` 部分更新，字段 `title`、`description`、`status_key`、`priority`、`assignee`（`{type,id}` 或 `null`）、`project_id`（或 `null`）、`start_date`、`due_date`（`null` 清空）。请求带 `revision` 时，改 `title` 或 `description` 必须与当前 `revision` 相等，否则 `409 stale_revision`（响应带当前的 `title`、`description`、`revision`）；任何成功的更新都让 `revision` 加一。状态改变且没给位置时，任务到目标列最上面。
- 换项目：目标项目的工作流没有任务当前的状态时，映射为同分类的第一个步骤，否则映射为 `todo`；不触发交接。归到 `project_id: null` 时适用 Default，状态必然合法。
- 负责人校验：`member` 必须是该工作区成员；`agent`、`squad` → `400 not_supported_yet`。
- 删除：创建者或 `owner`/`admin`。删除时子任务的 `parent_id` 清空；评论、活动、附件、置顶的清理由各自的任务接到这里（本任务留出 `OnIssueDeleted` 钩子列表）。
- 列表 `GET /api/issues`：过滤 `project_id`（或 `none`）、`status_key`（可多个）、`assignee`（`member:<id>` 或 `none`）、`priority`、`parent_id`、`q`（标题子串，不区分大小写）；排序 `sort=position|updated|created|priority|number`，默认 `position` 升序、并列时新创建的在前；`limit` 默认 50 最大 200，`cursor` 分页。响应 `{issues:[...], next_cursor}`。
- 任务响应：`id`、`number`、`identifier`、`title`、`description`、`status_key`、`priority`、`assignee`、`creator`、`project_id`、`parent_id`、`start_date`、`due_date`、`position`、`revision`、`created_at`、`updated_at`、`sub_issue_count`、`sub_issue_done_count`。
- 项目响应加 `progress: {done, total, cancelled, percent}`：`done` 是分类为 `done` 的任务数，`total` 是全部任务数减去分类为 `closed` 的，`percent` 向下取整，`total` 为 0 时是 0。
- 接口：`POST /api/issues`、`GET /api/issues`、`GET/PATCH/DELETE /api/issues/{issue}`。

- [ ] **Step 1: 写失败的测试**

```go
// issue_test.go
func TestCreateIssueDefaultsAndNumbering(t *testing.T)        // todo, none, number 1 then 2, identifier "ACM-1", creator member
func TestConcurrentCreatesGetDistinctConsecutiveNumbers(t *testing.T)   // 16 goroutines -> numbers 1..16 exactly once each
func TestFailedCreateDoesNotBurnANumber(t *testing.T)         // invalid title between two creates -> numbers 1 and 2
func TestDeletedNumberIsNotReused(t *testing.T)
func TestTitleRules(t *testing.T)                             // "", whitespace, 201 chars -> 400; NUL stripped
func TestNewIssueGoesToTopOfItsColumn(t *testing.T)           // list sorted by position: newest first
func TestIdentifierAndUUIDBothResolve(t *testing.T)           // "acm-2", "ACM-2", uuid; "ACM-999", "XYZ-1" -> 404
func TestPartialUpdateAndNullClears(t *testing.T)
func TestStaleRevisionIsRejected(t *testing.T)                // returns 409 with current title/description/revision; nothing overwritten
func TestRevisionNotRequiredForNonTextFields(t *testing.T)    // priority change without revision ok, revision still increments
func TestAssigneeMustBeMember(t *testing.T)                   // outsider -> 400 validation; agent/squad -> 400 not_supported_yet
func TestDeleteRequiresCreatorOrAdmin(t *testing.T)
func TestIssuesAreWorkspaceScoped(t *testing.T)               // every endpoint with another workspace's issue -> 404
func TestListFiltersAndSorts(t *testing.T)                    // each filter; priority order urgent,high,medium,low,none; cursor paging has no duplicates or gaps
func TestChildTakesParentProjectOnceAtCreate(t *testing.T)
func TestProjectProgress(t *testing.T)                        // 2 done, 1 in_progress, 1 cancelled -> done 2, total 3, cancelled 1, percent 66; empty -> 0
func TestDeletingProjectDetachesIssues(t *testing.T)
func TestStatusUsedByAnIssueCannotBeArchived(t *testing.T)

// issue_status_test.go
func TestStatusMustBeInApplicableWorkflow(t *testing.T)       // project workflow without in_review -> 409 status_not_in_workflow
func TestKeepingAStaleStatusIsLegal(t *testing.T)             // issue sits on a status later removed from the workflow; title edit still succeeds
func TestStatusChangeMovesToTopOfTargetColumn(t *testing.T)
func TestMoveIntoProjectRemapsMissingStatus(t *testing.T)     // same category first step, else todo

// issue_handoff_test.go
func TestHandoffOnStatusChangeAssignsTheMember(t *testing.T)
func TestHandoffOnCreateWithoutAssignee(t *testing.T)
func TestNoHandoffWhenRequestSetsAssignee(t *testing.T)
func TestNoHandoffWhenStatusUnchanged(t *testing.T)
func TestNoHandoffWithoutProject(t *testing.T)
func TestNoHandoffWhenMovingBetweenProjects(t *testing.T)
func TestNoHandoffWhenHandlerLeftTheWorkspace(t *testing.T)   // membership row removed; issue still enters the status, assignee unchanged
```

- [ ] **Step 2–4:** 失败、实现、`make test`、迁移 up/down/up。
- [ ] **Step 5: Commit** `feat(server): add issues with numbering, status rules and member handoff`

### Task 5: 看板位置和子任务

**Files:**
- Create: `server/internal/service/position.go`、`position_test.go`、`issue_move.go`、`issue_move_test.go`、`issue_parent.go`、`issue_parent_test.go`
- Modify: `server/pkg/db/queries/issues.sql`、`server/internal/handler/issues.go`

**Interfaces:**
- `service.Between(before, after *float64) (pos float64, ok bool)`：两者都空 → 0；只有 `after`（放到最上面）→ `after-1024`；只有 `before`（放到最下面）→ `before+1024`；都有 → 中点。中点与任一端相等，或两端间隔小于 `1e-6` 时 `ok` 为假。
- `POST /api/issues/{issue}/move {status_key, before_id?, after_id?}`：把任务放到 `status_key` 列里 `before_id`（它上面那张）和 `after_id`（它下面那张）之间。两者都不给 → 列的最上面。邻居必须在目标列里，且在当前顺序中相邻或至少顺序正确，否则 `409 stale_neighbours`。`ok` 为假时，在同一个事务里把整列按当前顺序重新编号（间隔 1024，从 0 起）再放置，对调用方透明。状态变化同样走 Task 4 的合法性检查和交接规则。
- 父子关系：`PATCH` 里的 `parent_id`（或 `null`）。规则：父任务必须在同一工作区；不能是自己；不能是自己的任何后代（用递归查询检查，不设深度上限）→ `409 parent_cycle`。子任务的状态与父任务互不影响。
- `GET /api/issues/{issue}/children`：直接子任务，按 `number` 升序。
- `sub_issue_done_count`：直接子任务里状态分类为 `done` 或 `closed` 的数量。
- 父任务删除时子任务的 `parent_id` 清空（Task 4 已做，这里补测试）。

- [ ] **Step 1: 写失败的测试**

```go
// position_test.go
func TestBetween(t *testing.T)                                 // each of the four shapes; equal ends -> !ok; gap 1e-7 -> !ok

// issue_move_test.go
func TestMoveBetweenNeighbours(t *testing.T)                   // resulting list order
func TestMoveToTopAndBottom(t *testing.T)
func TestMoveAcrossColumnsChangesStatusAndFiresHandoff(t *testing.T)
func TestMoveToStatusOutsideWorkflowIs409(t *testing.T)
func TestStaleNeighboursAre409(t *testing.T)                   // neighbour in another column, or before/after in wrong order
func TestRepeatedInsertsTriggerTransparentRebalance(t *testing.T)
// insert 80 times between the same two cards: every move succeeds; final order is exactly the insertion-reversed order
// between the two fixed cards; all positions in the column are distinct and multiples of 1024 at least once (a rebalance happened).
func TestRebalanceIsLimitedToOneColumnAndWorkspace(t *testing.T)   // other columns and other workspaces keep their positions

// issue_parent_test.go
func TestSetAndClearParent(t *testing.T)
func TestSelfParentIsRejected(t *testing.T)
func TestDeepCycleIsRejected(t *testing.T)                     // chain of 15: making the root a child of the leaf -> 409 parent_cycle, nothing changed
func TestParentInOtherWorkspaceIsRejected(t *testing.T)
func TestChildrenListedByNumberWithCounts(t *testing.T)        // done + cancelled children counted as finished
func TestDeletingParentDetachesChildren(t *testing.T)
func TestParentAndChildStatusAreIndependent(t *testing.T)
```

- [ ] **Step 2–4:** 失败、实现、`make test`。
- [ ] **Step 5: Commit** `feat(server): add board ordering with rebalance and sub-issues`

### Task 6: 活动记录

**Files:**
- Create: `server/migrations/012_issue_activities.{up,down}.sql`、`server/pkg/db/queries/issue_activities.sql`
- Create: `server/internal/service/activity.go`、`activity_test.go`
- Modify: `issue.go`、`issue_move.go`、`issue_parent.go`（写入活动）、`server/internal/handler/issues.go`

**Interfaces:**
- 表 `issue_activities`：`id`、`workspace_id`、`issue_id`、`actor_type`、`actor_id`、`action text`、`details jsonb`、`created_at`；索引 `(issue_id, created_at, id)`。
- 动作和 `details`：`created` `{}`；`status_changed` `{from, to, handoff?: {type, id}}`；`assignee_changed` `{from: {type,id}|null, to: ...}`；`priority_changed` `{from, to}`；`title_changed` `{from, to}`；`description_changed` `{}`；`start_date_changed`、`due_date_changed` `{from, to}`；`parent_changed` `{from, to}`（任务 ID）；`project_changed` `{from, to}`。【规划者定】最后两项参考产品不记录，设计文档要求"阶段流转历史"完整，所以加上。
- 一次更新改了几个字段就写几条。因交接而变的负责人不另写 `assignee_changed`，写在 `status_changed.handoff` 里。位置变化不记录。活动和任务的改动在同一个事务里写入。
- `GET /api/issues/{issue}/activities` → 按时间升序，最多返回最新的 500 条；超出时响应头 `X-Baton-Truncated: true`。
- 删除任务时删除它的活动（接到 `OnIssueDeleted`）。

- [ ] **Step 1: 写失败的测试**

```go
func TestCreateWritesCreatedActivity(t *testing.T)
func TestEachChangedFieldWritesOneEntry(t *testing.T)          // one PATCH with title+priority+due_date -> exactly three entries with exact details
func TestUnchangedFieldsWriteNothing(t *testing.T)             // PATCH with the same priority -> no entry
func TestStatusChangeWithHandoffIsOneEntry(t *testing.T)       // status_changed with handoff; no assignee_changed
func TestMoveWithinColumnWritesNothing(t *testing.T)
func TestParentAndProjectChangesAreRecorded(t *testing.T)
func TestDescriptionChangeStoresNoText(t *testing.T)
func TestActivitiesRollBackWithTheUpdate(t *testing.T)         // failing update (stale revision) writes no entry
func TestActivitiesOrderedAndCappedWithHeader(t *testing.T)    // insert 501 rows directly -> 500 newest returned oldest-first, header set
func TestDeletingIssueRemovesActivities(t *testing.T)
func TestActivitiesAreWorkspaceScoped(t *testing.T)
```

- [ ] **Step 2–4:** 失败、实现、`make test`、迁移 up/down/up。
- [ ] **Step 5: Commit** `feat(server): record an activity timeline for issues`

### Task 7: 评论

**Files:**
- Create: `server/migrations/013_comments.{up,down}.sql`、`server/pkg/db/queries/comments.sql`
- Create: `server/internal/service/comment.go`、`mention.go`、`comment_test.go`、`mention_test.go`
- Create: `server/internal/handler/comments.go`、`comments_test.go`

**Interfaces:**
- 表 `comments`：`id`、`workspace_id`、`issue_id`、`root_id uuid`（顶层评论为空，回复指向顶层评论）、`reply_to_id uuid`（直接回复的那一条）、`author_type`、`author_id`、`body text`、`is_note bool`、`mentions jsonb`、`revision int default 1`、`deleted_at`、`created_at`、`updated_at`；索引 `(issue_id, created_at, id)`。
- 正文是 Markdown，1 到 100,000 个字符。回复 `reply_to_id` 时，`root_id` 取被回复评论的 `root_id`，它为空则取被回复评论自己；被回复的评论必须属于同一任务且未删除。
- `/note`：正文去掉前导空白后第一个词恰好是 `/note`（不区分大小写，`/notes` 不算）→ `is_note` 为真。计划二里它只被存储和展示。
- 提及（`mention.go`）：存储形式是 Markdown 链接，文字为 `@名字`，目标为 `mention://member/<用户ID>`（保留 `agent`、`squad`、`issue` 三种类型，`issue` 的文字不带 `@`）。`ParseMentions(body) []Mention`：忽略行内代码和围栏代码块里的；同一目标只算一次；引用块里的算。保存时把解析结果写进 `mentions`；`member` 类型的 ID 必须是工作区成员，否则 `400 validation`。
- 编辑：作者或 `owner`/`admin`；必须带 `revision` 且等于当前值，否则 `409 stale_revision`（带当前正文和版本）。删除：作者或 `owner`/`admin`。没有回复的评论直接删除；有回复的顶层评论变成占位（`body` 清空、`deleted_at` 置值、作者保留），最后一条回复被删后占位一并删除。占位不能编辑、不能被回复。
- 接口：`GET /api/issues/{issue}/comments`（按时间升序，占位带 `deleted: true`，最多最新的 1000 条，超出同样用 `X-Baton-Truncated`）；`POST /api/issues/{issue}/comments {body, reply_to_id?, attachment_ids?}`（`attachment_ids` 在 Task 8 生效）；`PATCH /api/comments/{id} {body, revision}`；`DELETE /api/comments/{id}`。
- 删除任务时删除它的全部评论。

- [ ] **Step 1: 写失败的测试**

```go
// mention_test.go
func TestParseMentions(t *testing.T)
// member link -> one mention; duplicate target -> one; inside `code` and fenced block -> ignored; inside "> quote" -> counted;
// issue kind without "@"; malformed scheme or non-uuid id -> ignored; plain "@name" text -> ignored.
func TestIsNote(t *testing.T)   // "/note x", "  /NOTE x", "/note" -> true; "/notes x", "x /note", "/notex" -> false

// comment_test.go
func TestCreateRootAndReply(t *testing.T)                       // reply to a reply gets the same root
func TestReplyMustTargetLiveCommentOfSameIssue(t *testing.T)    // other issue, deleted, unknown -> 400/404
func TestBodyLimits(t *testing.T)                               // empty, whitespace, 100001 chars -> 400
func TestMentionOfNonMemberIsRejected(t *testing.T)
func TestEditRequiresAuthorOrAdminAndFreshRevision(t *testing.T)
func TestDeleteWithoutRepliesRemovesRow(t *testing.T)
func TestDeleteRootWithRepliesLeavesPlaceholder(t *testing.T)   // body empty, deleted true, replies intact
func TestPlaceholderGoesWhenLastReplyDeleted(t *testing.T)
func TestPlaceholderCannotBeEditedOrRepliedTo(t *testing.T)
func TestListOrderAndCap(t *testing.T)
func TestDeletingIssueRemovesComments(t *testing.T)
func TestCommentsAreWorkspaceScoped(t *testing.T)

// comments_test.go
func TestCommentResponseShape(t *testing.T)                     // keys incl. is_note, mentions, deleted, revision
func TestCommentWriteWithoutCSRFIs403(t *testing.T)
```

- [ ] **Step 2–4:** 失败、实现、`make test`、迁移 up/down/up。
- [ ] **Step 5: Commit** `feat(server): add threaded comments with notes and mentions`

### Task 8: 附件

**Files:**
- Create: `server/migrations/014_attachments.{up,down}.sql`、`server/pkg/db/queries/attachments.sql`
- Create: `server/internal/storage/storage.go`、`local.go`、`local_test.go`
- Create: `server/internal/service/attachment.go`、`attachment_test.go`
- Create: `server/internal/handler/attachments.go`、`attachments_test.go`
- Modify: `server/internal/config/config.go`、`.env.example`、`issue.go`、`comment.go`、`README.md`

**Interfaces:**
- 配置：`BATON_STORAGE_DIR`（默认 `./data/storage`，加进 `.gitignore`）、`BATON_MAX_UPLOAD_MB`（默认 25，范围 1 到 1024）。
- `storage.Storage` 接口：`Put(ctx, key string, r io.Reader) (size int64, err error)`、`Open(ctx, key) (io.ReadSeekCloser, error)`、`Delete(ctx, key) error`。`storage.NewLocal(dir)`：键形如 `<workspace_id>/<attachment_id>`，只接受由十六进制和连字符组成的两段，拒绝任何含 `..`、绝对路径或多余分隔符的键；写入先写临时文件再改名；目录权限 0700、文件 0600。
- 表 `attachments`：`id`、`workspace_id`、`uploader_type`、`uploader_id`、`issue_id`、`comment_id`（一个附件最多绑定其一；刚上传时两者都空）、`filename`、`content_type`、`size bigint`、`storage_key`、`created_at`、`bound_at`。
- 上传 `POST /api/attachments`（`multipart/form-data`，字段 `file`）：超过上限 → `413 file_too_large`（边读边限，不把整个文件读进内存）；文件名去掉路径成分和控制字符，截到 255 个字符，空则 `file`；`content_type` 由服务端嗅探前 512 字节得出，不信任客户端声明。返回 `{id, filename, content_type, size, url}`，`url` 是 `/api/attachments/<id>`。
- 绑定：`PATCH /api/issues/{issue}` 的 `description_attachment_ids`（整组替换：不在列表里的原有描述附件解绑并删除），以及创建评论时的 `attachment_ids`。被绑定的附件必须属于同一工作区、由当前用户上传、尚未绑定，否则 `400 validation`（不区分"不存在"和"不属于你"）。绑定和它所属的写入在同一个事务里；评论已被删除则整体失败。
- 下载 `GET /api/attachments/{id}`：只凭会话 Cookie 或令牌认证，工作区取自附件本身，调用者不是该工作区成员或附件不存在都返回同样的 `404 not_found`。图片（`image/png`、`image/jpeg`、`image/gif`、`image/webp`）用 `Content-Disposition: inline`，其余一律 `attachment`；`?download=1` 强制下载。响应头固定带 `X-Content-Type-Options: nosniff` 和 `Content-Security-Policy: default-src 'none'; sandbox`。SVG 和 HTML 永远按下载处理。支持 `Range`。
- 删除 `DELETE /api/attachments/{id}`：上传者或 `owner`/`admin`。
- 清理：删除评论、删除任务时删除它们的附件记录，事务提交后删除存储里的文件（删除文件失败只记日志）。从未绑定且超过 24 小时的上传，由服务启动时和之后每小时一次的清理任务删除（用注入的时钟）。
- 任务响应加 `attachments: [...]`（描述附件）；评论响应加 `attachments`。`GET /api/issues/{issue}/attachments` 返回该任务描述和全部评论的附件。

- [ ] **Step 1: 写失败的测试**

```go
// local_test.go
func TestLocalPutOpenDelete(t *testing.T)
func TestLocalRejectsUnsafeKeys(t *testing.T)                   // "../x", "/abs", "a/b/c", "a/../b", "a\\b", "" -> error, nothing written outside dir
func TestLocalFilePermissions(t *testing.T)                     // dir 0700, file 0600

// attachment_test.go / attachments_test.go
func TestUploadSniffsTypeAndSanitisesName(t *testing.T)         // PNG bytes declared text/plain -> image/png; "../../etc/passwd" -> "passwd"; control chars removed
func TestUploadOverLimitIs413(t *testing.T)                     // limit 1 MB, 1 MB + 1 byte body; no file left in storage
func TestBindToCommentOnCreate(t *testing.T)
func TestBindDescriptionReplacesTheSet(t *testing.T)            // removed attachment row and file are gone
func TestCannotBindSomeoneElsesOrOtherWorkspaceOrAlreadyBound(t *testing.T)   // identical 400 body in all three cases and for a random id
func TestBindFailsWhenCommentWasDeleted(t *testing.T)
func TestDownloadRequiresMembershipOfTheAttachmentsWorkspace(t *testing.T)    // non-member and random id -> byte-identical 404
func TestDownloadHeaders(t *testing.T)                          // png inline; pdf attachment; svg and html attachment; nosniff + CSP always; download=1 forces attachment
func TestDownloadSupportsRange(t *testing.T)
func TestDeleteRequiresUploaderOrAdmin(t *testing.T)
func TestDeletingCommentOrIssueRemovesFiles(t *testing.T)       // files gone after commit
func TestOrphanSweepRemovesOnlyOldUnbound(t *testing.T)         // 23h unbound kept, 25h unbound removed, old bound kept
func TestUploadWithoutCSRFIs403(t *testing.T)
```

- [ ] **Step 2–4:** 失败、实现、`make test`、迁移 up/down/up。README 加上附件存放位置和大小上限两句。
- [ ] **Step 5: Commit** `feat(server): add attachments on a pluggable local storage`

### Task 9: 置顶

**Files:**
- Create: `server/migrations/015_pins.{up,down}.sql`、`server/pkg/db/queries/pins.sql`、`server/internal/service/pin.go`、`pin_test.go`、`server/internal/handler/pins.go`、`pins_test.go`

**Interfaces:**
- 表 `pins`：`id`、`workspace_id`、`user_id`、`item_type`（`issue`/`project`）、`item_id`、`position int`、`created_at`；唯一 `(workspace_id, user_id, item_type, item_id)`。
- `GET /api/pins`（只有自己的，按 `position`；目标已不存在的置顶不返回并顺手删除）；`POST /api/pins {item_type, item_id}` → 201（目标必须在本工作区，否则 404；重复 → `409 already_pinned`；新置顶排在最后）；`DELETE /api/pins/{item_type}/{item_id}` → 204；`PUT /api/pins/order {ids}`（必须恰好是自己的全部置顶）。每人每个工作区最多 50 个 → `409 pin_limit`。【规划者定】
- 响应里每项带展示用的 `title`（任务标题或项目名）和任务的 `identifier`。
- 删除任务、项目时删除指向它们的置顶。

- [ ] **Step 1: 写失败的测试**

```go
func TestPinAndListInOrder(t *testing.T)
func TestPinsArePerUser(t *testing.T)                           // second member sees none of the first member's pins
func TestDuplicatePinIs409(t *testing.T)
func TestPinTargetMustExistInWorkspace(t *testing.T)            // other workspace's issue -> 404
func TestReorderNeedsTheCompleteSet(t *testing.T)
func TestPinLimit(t *testing.T)
func TestDeletedTargetDropsPin(t *testing.T)
func TestUnpin(t *testing.T)
```

- [ ] **Step 2–4:** 失败、实现、`make test`、迁移 up/down/up。
- [ ] **Step 5: Commit** `feat(server): add personal pins for issues and projects`

### Task 10: 实时推送

**Files:**
- Create: `server/internal/realtime/hub.go`、`event.go`、`conn.go`、`hub_test.go`
- Create: `server/internal/handler/realtime.go`、`realtime_test.go`
- Create: `server/internal/service/events.go`（发布接口）
- Modify: 各服务（提交后发布）、`handler.go`、`server/cmd/server/main.go`、`config.go`

**Interfaces:**
- `realtime.Event{Type string; WorkspaceID uuid.UUID; Actor {Type, ID}; Payload any; UserID *uuid.UUID}`；`UserID` 非空时只发给该用户在该工作区的连接。
- `realtime.Hub`：`Publish(Event)`（不阻塞；慢连接的发送队列满了就断开它）、`Serve(ctx, conn, userID, workspaceID)`、`Close()`。每条连接属于一个用户和一个工作区。服务端每 30 秒发 ping，60 秒没收到 pong 断开；入站消息上限 4 KB，除 pong 外一律忽略。
- `service.Publisher` 接口 `Publish(realtime.Event)`；服务在事务**提交之后**调用。测试用的记录型实现放在 `testutil`。
- 事件类型和负载：`issue:created`、`issue:updated`（完整的任务响应）、`issue:deleted` `{id}`；`comment:created`、`comment:updated`（完整评论响应）、`comment:deleted` `{id, issue_id, placeholder: bool}`；`activity:created` `{issue_id}`；`issue_attachments:changed` `{issue_id}`；`project:created`、`project:updated`（完整）、`project:deleted` `{id}`；`project_resource:changed` `{project_id}`；`issue_status:changed` `{}`；`issue_workflow:changed` `{}`；`pin:changed` `{}`（只发给本人）。整列重排后另发 `issue_positions:changed` `{status_key}`。
- `GET /api/realtime?workspace_id=<uuid>`（WebSocket 升级）：浏览器用会话 Cookie 认证；必须是该工作区成员，否则在升级前返回 403；`Origin` 头必须与 `BATON_APP_URL` 同源，或在 `BATON_ALLOWED_ORIGINS`（逗号分隔，默认空）里，否则 403。没有 `Origin` 头的请求只接受令牌认证（`Authorization: Bearer`）。
- 服务优雅退出时关闭所有连接。

- [ ] **Step 1: 写失败的测试**

```go
// hub_test.go
func TestPublishReachesOnlyTheWorkspace(t *testing.T)
func TestUserScopedEventReachesOnlyThatUsersConnections(t *testing.T)   // two tabs of the user get it; another member does not
func TestSlowConsumerIsDisconnectedWithoutBlockingPublish(t *testing.T)
func TestHubCloseEndsAllConnections(t *testing.T)

// realtime_test.go (real websocket client against httptest server)
func TestUpgradeRequiresMembership(t *testing.T)                // non-member 403; unknown workspace 403; unauthenticated 401
func TestUpgradeChecksOrigin(t *testing.T)                      // evil origin 403; app origin ok; no origin + cookie 403; no origin + bearer ok
func TestIssueLifecycleEventsArriveAfterCommit(t *testing.T)    // create, update, delete -> three events with exact types; payload of the first equals GET response
func TestFailedWritePublishesNothing(t *testing.T)              // stale revision -> no event
func TestCommentAndActivityEvents(t *testing.T)
func TestPinEventIsPrivate(t *testing.T)
func TestStatusAndWorkflowEventsCarryNoRows(t *testing.T)
func TestRebalanceEmitsPositionsChanged(t *testing.T)
```

- [ ] **Step 2–4:** 失败、实现、`make test`（带 `-race`）。
- [ ] **Step 5: Commit** `feat(server): push committed changes to browsers over websocket`

### Task 11: 切换工作流和移除步骤时迁移任务

**Files:**
- Create: `server/internal/service/workflow_remap.go`、`workflow_remap_test.go`
- Modify: `project.go`、`workflow.go`、`server/internal/handler/projects.go`、`workflows.go`

**Interfaces:**
- `GET /api/projects/{id}/workflow-preview?workflow_id=`：返回切换到该工作流后会"无处可去"的状态及各自的任务数 `{missing: [{status_key, issue_count}]}`。
- `PUT /api/projects/{id}/workflow {workflow_id|null, remap: {<from_key>: <to_key>}}`：`owner`/`admin`，或是该项目的成员负责人。`missing` 里的每个状态都必须在 `remap` 里给出目标，目标必须是新工作流的步骤，否则 `400 validation`（带缺哪个键）。迁移任务和切换在同一个事务里完成。这是管理操作：不交接、不改负责人；每条被迁移的任务写一条 `status_changed` 活动（`details.reason: "workflow_switch"`）；被迁移的任务放到目标列最上面，保持它们原来的相对顺序。
- `PUT /api/workflows/{id}` 移除了仍有任务的步骤时：请求必须带 `remap`，规则同上（只影响使用该工作流的项目里的任务；Default 的步骤跟随状态库，不走这里）。没带 → `409 steps_in_use`（带各状态的任务数）。
- 两个操作成功后分别发 `project:updated`、`issue_workflow:changed`，并对每条被迁移的任务发 `issue:updated`。

- [ ] **Step 1: 写失败的测试**

```go
func TestPreviewListsOnlyStatusesMissingFromTarget(t *testing.T)
func TestSwitchRequiresACompleteRemap(t *testing.T)            // missing key -> 400 naming it; target not in workflow -> 400
func TestSwitchMovesIssuesAtomically(t *testing.T)             // force a failure mid-way (invalid target for the second key) -> nothing changed
func TestSwitchDoesNotHandOffOrReassign(t *testing.T)          // target step has a member handler; assignees unchanged
func TestSwitchWritesActivityWithReason(t *testing.T)
func TestRemappedIssuesKeepRelativeOrderOnTop(t *testing.T)
func TestIssuesWithStatusInBothWorkflowsAreUntouched(t *testing.T)   // same position, no activity
func TestOnlyAdminsOrMemberLeadMaySwitch(t *testing.T)
func TestRemovingAStepWithIssuesNeedsRemap(t *testing.T)       // 409 steps_in_use with counts; with remap -> moved
func TestRemovingAStepOnlyAffectsProjectsUsingTheWorkflow(t *testing.T)
func TestSwitchBackToDefault(t *testing.T)                     // workflow_id null; never needs a remap
```

- [ ] **Step 2–4:** 失败、实现、`make test`。
- [ ] **Step 5: Commit** `feat(server): remap issues when a workflow is switched or a step removed`

### Task 12: 命令行的任务命令

**Files:**
- Create: `server/internal/cli/issue.go`、`comment.go`、`output.go`、`issue_test.go`
- Modify: `server/internal/cli/root.go`、`README.md`

**Interfaces:**
- 命令（都需登录和当前工作区）：`baton issue list [--project <id>] [--status <key>...] [--assignee me|none] [--limit N]`；`baton issue get <id|IDENTIFIER>`；`baton issue create --title <t> [--description <d>|--description-file <path>|-] [--project <id>] [--status <key>] [--priority <p>] [--parent <id>]`；`baton issue status <id> <status_key>`；`baton issue assign <id> <me|none|member:<uuid>>`；`baton issue comment add <id> (--body <b>|--body-file <path>|-) [--reply-to <comment_id>]`；`baton issue comment list <id>`；`baton status list`；`baton project list`。
- 全局 `--output table|json`（默认 `table`）。`json` 输出就是接口返回的对象或数组，稳定可解析；`table` 给人看。错误一律走 stderr，退出码非零；`409 status_not_in_workflow` 等业务错误的消息里带上服务端的 `code`。
- 命令行不引入服务端的包，只走 HTTP，沿用计划一的 `Client` 和脱敏输出。

- [ ] **Step 1: 写失败的测试**（`httptest` 模拟接口）

```go
func TestIssueListTableAndJSON(t *testing.T)                   // json is valid and equals the fake server's array; table has identifier, status, title columns
func TestIssueCreateSendsExpectedBody(t *testing.T)            // incl. description from file and from stdin "-"
func TestIssueGetAcceptsIdentifier(t *testing.T)
func TestIssueStatusMapsConflictCode(t *testing.T)             // server 409 status_not_in_workflow -> stderr contains the code, exit non-zero
func TestIssueAssignMeResolvesCurrentUser(t *testing.T)
func TestCommentAddAndList(t *testing.T)
func TestCommandsNeedWorkspace(t *testing.T)                   // no workspace_id configured -> error mentioning "baton workspace use"
func TestOutputNeverContainsToken(t *testing.T)
```

- [ ] **Step 2–4:** 失败、实现、`make test`、`make cli`。README 加一小节。
- [ ] **Step 5: Commit** `feat(cli): add issue, comment, status and project commands`

### Task 13: `core`：接口、查询和实时同步

**Files:**
- Create: `packages/core/api/schema-work.ts`（或拆成 `schemas/` 下若干文件）、扩展 `client.ts`
- Create: `packages/core/statuses/`、`workflows/`、`projects/`、`issues/`、`comments/`、`attachments/`、`pins/`（各含 `queries.ts`、`mutations.ts`、`index.ts` 和测试）
- Create: `packages/core/realtime/socket.ts`、`sync.ts`、`realtime.test.ts`
- Create: `packages/core/issues/position.ts`、`workflow-rules.ts` 及测试

**Interfaces:**
- 每个资源的 zod schema 把服务端的 snake_case 转成 camelCase；未知的 `category`、`priority`、项目 `status`、活动 `action` 都有兜底而不是让解析失败。
- `ApiClient` 新方法覆盖 Task 1 到 11 的全部接口，命名 `listIssues`、`getIssue`、`createIssue`、`updateIssue`、`moveIssue`、`deleteIssue`、`listChildren`、`listActivities`、`listComments`、`createComment`、`updateComment`、`deleteComment`、`uploadAttachment(file, {onProgress?, signal?})`、`deleteAttachment`、`listStatuses`……。上传用 `FormData`，不设 `Content-Type`（由运行环境带上边界）。
- 查询键全部以工作区 ID 开头：`["ws", wsId, "issues", filters]`、`["ws", wsId, "issue", idOrIdentifier]`、`["ws", wsId, "comments", issueId]`……。导出 `workKeys`。
- 变更钩子在成功后更新或作废相关缓存；`useMoveIssueMutation` 乐观地移动卡片，失败时回滚并把错误交给调用方。
- `effectiveNext(steps, key)`、`applicableSteps(project, workflows, statuses)`、`canMoveTo(...)`：与服务端规则一致的纯函数，用来在拖拽前就禁用非法的落点。
- `createRealtimeSocket({url, WebSocketImpl?, onEvent, onStatus})`：断线后按 1 秒起、上限 30 秒、带抖动的指数退避无限重连；重连成功后回调 `onStatus("reconnected")`。
- `applyRealtimeEvent(queryClient, wsId, event)`：`issue:*` 和 `comment:*` 直接改缓存里的条目并作废依赖它的列表；其余事件按前缀作废对应的数据；重连后作废该工作区的全部数据。同一事件执行两次结果不变。

- [ ] **Step 1: 写失败的测试**（每个资源至少：schema 的转换和兜底、请求的方法路径和线上字段、关键的缓存行为）

```ts
// issues
test("issue schema maps fields and falls back on unknown priority")
test("listIssues encodes filters, multi status and cursor")
test("updateIssue sends null to clear dates and omits untouched fields")
test("moveIssue optimistic update reorders the cached column and rolls back on 409")
test("stale revision error exposes the server's current title, description and revision")
// workflow rules
test("effectiveNext matches the server table")            // same cases as TestDefaultNext
test("canMoveTo forbids statuses outside the applicable workflow but allows staying")
// comments, attachments, pins, statuses, workflows, projects: shape + wire tests
test("uploadAttachment sends FormData without a content-type header and reports progress")
// realtime
test("socket reconnects with capped exponential backoff and jitter")     // fake WebSocket + fake timers
test("reconnect invalidates everything under the workspace key")
test("issue:updated patches the cached issue and the lists containing it")
test("issue:deleted removes it from lists and detail")
test("comment events patch the thread; applying the same event twice is a no-op")
test("status and workflow events invalidate their lists only")
test("events for another workspace are ignored")
```

- [ ] **Step 2–4:** 失败、实现、`pnpm test`、`pnpm typecheck`、`pnpm lint`。
- [ ] **Step 5: Commit** `feat(web): add core queries, mutations and realtime sync for work items`

### Task 14: 设置页：状态库和工作流

**Files:**
- Create: `packages/views/settings/statuses-page.tsx`、`workflows-page.tsx`、`workflow-editor.tsx` 及测试
- Create: `apps/web/app/[slug]/settings/statuses/page.tsx`、`workflows/page.tsx`、`workflows/[id]/page.tsx`
- Modify: `packages/views/layout/app-shell.tsx`（设置入口）、`i18n/zh.ts`、`packages/core/paths`

**Interfaces:**
- 状态库页：按四个分类分组列出；内置状态标明且不可编辑；`owner`/`admin` 可在组内新增（名称、颜色）、改名、改色、组内拖拽排序、归档；成员只读。归档遇到 `status_in_use` 时提示先把任务移走。
- 工作流页：列表显示每条工作流的步骤概览和使用它的项目数；Default 标明不可删除。编辑器：名称、说明；从状态库里勾选步骤；中间步骤可拖拽排序，首尾固定并说明原因；每步设置交接（不交接、交给成员）、给处理者的指示、"做完移到"（下拉，显示默认值）、"不接受退回"。保存前本地校验规则；服务端的 `steps_in_use` 弹出迁移对话框（为每个受影响的状态选择去向）。
- 所有文案在 `zh.ts`；错误用计划一的 `errorMessage`，新增的错误码都要有文案。

- [ ] **Step 1: 写失败的测试**

```tsx
test("statuses are grouped by category in order, builtins are read-only")
test("a member sees no write controls")
test("creating a custom status adds it to its category")
test("archive of an in-use status shows the explanation")
test("workflow editor keeps head and tail fixed and reorders only the middle")
test("workflow editor shows the computed default for 'when done move to'")
test("backlog, done and cancelled offer no handoff control")
test("saving with a removed in-use step opens the remap dialog and resubmits with the mapping")
test("validation errors appear on the offending step")
```

- [ ] **Step 2–4:** 失败、实现、`pnpm test`、`pnpm typecheck`、`pnpm lint`、`pnpm build`。
- [ ] **Step 5: Commit** `feat(web): add status library and workflow settings`

### Task 15: 项目页面

**Files:**
- Create: `packages/views/projects/projects-page.tsx`、`project-page.tsx`、`project-form.tsx`、`resources-panel.tsx`、`workflow-switch-dialog.tsx` 及测试
- Create: `apps/web/app/[slug]/projects/page.tsx`、`projects/[id]/page.tsx`
- Modify: `app-shell.tsx`（导航）、`zh.ts`、`paths`

**Interfaces:**
- 项目列表：名称、图标、状态、负责人、进度条、目标日期；可新建。
- 项目页：头部可改名称、图标、状态、优先级、负责人、起止日期、说明；进度（完成数、范围内总数、已取消数）；资源面板（列出、添加仓库地址和可选的分支或提交、改标签、移除；本地目录类型只读显示，添加入口留到有执行端之后）；工作流选择（`owner`/`admin` 或成员负责人可见）：选择后先请求预览，有"无处可去"的状态时弹出对话框逐个选择去向，再提交；项目的任务看板嵌入在下方（Task 16 的组件）。
- 删除项目需确认，并说明任务不会被删除。

- [ ] **Step 1: 写失败的测试**

```tsx
test("project list shows progress from the api and opens the create dialog")
test("create validates the name and target date before the request")
test("adding a repository validates the url locally and shows 409 duplicate under the field")
test("local directory resources are shown read-only")
test("workflow switch with nothing missing submits directly")
test("workflow switch with missing statuses requires a target for each before submit is enabled")
test("a plain member who is not the lead does not see the workflow control")
test("delete asks for confirmation and explains issues are kept")
```

- [ ] **Step 2–4:** 失败、实现、检查和构建。
- [ ] **Step 5: Commit** `feat(web): add project pages with resources and workflow switching`

### Task 16: 任务列表和看板

**Files:**
- Create: `packages/views/issues/issues-page.tsx`、`board.tsx`、`board-column.tsx`、`issue-card.tsx`、`issue-list.tsx`、`issue-filters.tsx`、`create-issue-dialog.tsx`、`handoff-confirm.tsx` 及测试
- Create: `packages/core/issues/view-store.ts`（每个工作区的视图偏好：看板或列表、隐藏的列）
- Create: `apps/web/app/[slug]/issues/page.tsx`；修改 `[slug]/page.tsx` 跳到任务页
- Create: `apps/web/platform/realtime.tsx`（建立连接、把事件交给 `applyRealtimeEvent`、显示断线提示）

**Interfaces:**
- 任务页有看板和列表两种视图，共用同一组过滤（状态、负责人、项目、优先级、标题搜索）。视图选择和隐藏的列存在本地（经 `StorageAdapter`），默认看板、默认隐藏 `cancelled` 列。
- 看板：列是适用工作流的步骤，按工作流顺序；不带项目过滤时用 Default。空列也画出来作为落点。任务停在工作流已不包含的状态上时，归到看板末尾的"其他状态"区域，可以从那里拖走。
- 卡片显示标识符、标题、优先级、负责人、子任务进度。点击进入任务页。
- 拖拽（`@dnd-kit`）：列内拖动改顺序，跨列拖动改状态并放到落点位置；发 `moveIssue`，带上落点的上下邻居。乐观更新，服务端拒绝时卡片回到原位并提示原因。落点不在卡片的适用工作流里时该列显示为不可放置。目标步骤配置了交接且会触发时，先弹确认框，写明任务会交给谁。键盘可操作（`@dnd-kit` 的键盘传感器），并有读屏播报。
- 新建任务对话框：标题必填；可选项目、状态、优先级、负责人、父任务、描述；在项目里新建且未选负责人、起始状态有交接时，对话框提示会交给谁。
- 列表视图按状态分组显示相同的任务。
- 实时：其他标签页或命令行的改动不用刷新就出现；断线时页面顶部出现提示，重连后消失并刷新数据。

- [ ] **Step 1: 写失败的测试**

```tsx
test("board columns follow the applicable workflow order; cancelled is hidden by default")
test("issues on a status outside the workflow appear under 'other statuses'")
test("dropping between two cards calls moveIssue with those neighbours")
test("dropping on a column outside the card's workflow is refused before any request")
test("a server refusal rolls the card back and shows the reason")
test("a move that triggers a handoff asks for confirmation naming the member, and cancel leaves the card in place")
test("create dialog requires a title and announces the handoff target when one applies")
test("filters combine and are sent to the api; clearing them restores the full board")
test("view choice and hidden columns persist through the storage adapter")
test("a realtime issue:updated from another client moves the card without a refetch of the page")
test("the offline banner shows on disconnect and clears on reconnect")
```

- [ ] **Step 2–4:** 失败、实现、检查和构建。
- [ ] **Step 5: Commit** `feat(web): add the issue board and list with drag and drop and live updates`

### Task 17: 任务页、评论、附件、置顶

**Files:**
- Create: `packages/views/issues/issue-page.tsx`、`issue-sidebar.tsx`、`description-editor.tsx`、`sub-issues.tsx`、`timeline.tsx`、`comment-thread.tsx`、`comment-editor.tsx`、`attachment-list.tsx`、`conflict-dialog.tsx`、`markdown.tsx` 及测试
- Create: `packages/views/layout/pins.tsx` 及测试
- Create: `apps/web/app/[slug]/issues/[issue]/page.tsx`
- Modify: `app-shell.tsx`（侧边栏置顶区）、`zh.ts`

**Interfaces:**
- 地址用标识符：`/<slug>/issues/ACM-12`；用 UUID 打开时加载后把地址替换成标识符。
- 主栏：标题（就地编辑）、描述（Markdown 编辑和预览）、子任务列表（进度、新建子任务、点击进入）、时间线、评论框。侧栏：状态（只列适用工作流的步骤，触发交接时同样确认）、优先级、负责人、项目、父任务、起止日期、文件区（描述和全部评论的附件）。右上角：置顶或取消置顶、删除（需确认，说明子任务会保留）。
- `Markdown` 组件：`react-markdown` + `remark-gfm` + `rehype-sanitize`，不渲染原始 HTML；链接加 `rel="noopener noreferrer"` 并在新标签页打开；`mention://member/<id>` 渲染成成员名的标签，不是可点的外链；图片只允许本站 `/api/attachments/` 的地址，其他来源的图片渲染成链接。
- 保存标题或描述遇到 `stale_revision`：弹出冲突对话框，并排显示"你的版本"和"当前版本"，可选择覆盖（带新版本号重试）或放弃。评论编辑同理。
- 时间线：评论和活动按时间合并。同一个人两分钟内连续的同类活动折叠成一条；较早的连续活动折叠成"N 条活动"，最近的一段展开。评论按顶层评论分组，回复平铺在下面；占位显示"评论已删除"。`/note` 评论带"备注"标记。
- 评论编辑器：Markdown 文本框；输入 `@` 弹出成员列表，选中后插入提及链接；可上传附件（显示进度、可取消、失败可重试），图片上传后在正文里插入 Markdown 图片；发送期间禁用，失败后保留已输入的内容。
- 侧边栏置顶区：列出自己的置顶（任务带标识符），可拖拽排序、可取消；目标被删除后自动消失。

- [ ] **Step 1: 写失败的测试**

```tsx
test("opening by uuid replaces the url with the identifier")
test("title edit saves on blur and shows the conflict dialog on stale revision; overwrite retries with the new revision")
test("status picker lists only the applicable workflow's steps")
test("sub-issue list shows progress and creates a child with the parent's project")
test("timeline merges comments and activity oldest first and folds same-actor same-action entries within two minutes")
test("a deleted root with replies renders as a placeholder with its replies")
test("note comments are labelled")
test("typing @ opens the member list and inserts a mention link; the rendered comment shows the member's name")
test("markdown never renders raw html, and renders foreign images as links")
test("upload shows progress, can be cancelled, and a failed upload keeps the draft")
test("a failed send keeps the typed comment")
test("files panel lists description and comment attachments")
test("pin toggles and the sidebar list updates; pins can be reordered")
test("delete asks for confirmation and navigates to the issues page after the server confirms")
test("a realtime comment:created from another client appears in the thread")
```

- [ ] **Step 2–4:** 失败、实现、检查和构建。
- [ ] **Step 5: Commit** `feat(web): add the issue page with comments, attachments and pins`

### Task 18: 端到端测试和文档

**Files:**
- Create: `e2e/work.spec.ts`、`e2e/realtime.spec.ts`、`e2e/attachments.spec.ts`
- Modify: `e2e/support/env.ts`（给端到端服务一个独立的临时存储目录，结束后删除）、`README.md`

**Interfaces:**
- 沿用计划一的端到端环境（独立数据库 `baton_e2e`、独立端口、Chromium、单线程、每个测试用独立的账号和工作区、不用固定等待）。

- [ ] **Step 1: 写失败的测试**

```ts
// work.spec.ts
test("create a project, add a repository, create issues, and see them on the board")
test("drag a card to another column and within a column; the order survives a reload")
test("a workflow with a member handoff reassigns the issue after confirmation")
test("switching a project's workflow asks where issues on a missing status should go")
test("sub-issues: create a child, see parent progress, a cycle is refused via the api")
test("issue page: edit description, comment, reply, edit and delete a comment with replies leaves a placeholder")
test("pin an issue and reorder pins in the sidebar")
test("the cli lists and creates issues that then appear in the browser")   // baton issue create ... ; page shows it without reload

// realtime.spec.ts
test("a second browser context sees a new issue, a status change and a new comment without reloading")
test("after the server restarts, the offline banner shows and data refreshes on reconnect")

// attachments.spec.ts
test("upload an image in a comment, see it inline, download a non-image file")
test("another workspace's member gets 404 for the attachment url")
test("an svg upload is served as a download with nosniff and a sandboxing csp")
```

- [ ] **Step 2:** Run `BATON_E2E_SERVER_PORT=28080 pnpm test:e2e` — Expected: FAIL。
- [ ] **Step 3:** 让测试通过。测试暴露的真实缺陷在所属的那一层修掉并补上那一层的测试，不在端到端测试里绕过。
- [ ] **Step 4:** 连续三遍全部通过；`BATON_E2E_SERVER_PORT=28080 make check` 通过。
- [ ] **Step 5:** README 增补：项目、状态库、工作流、看板、任务页、附件存放位置和大小上限、命令行的任务命令。只写已经存在的功能。
- [ ] **Step 6: Commit** `test: add end-to-end coverage for projects, issues, comments and realtime`
