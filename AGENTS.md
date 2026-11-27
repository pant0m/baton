# 仓库规范

接力（Baton）是一个让人和智能体在任务上协作的平台：任务在工作流的各个状态之间交接，每一步由人、智能体或小队接手。本文件适用于在这个仓库里工作的所有编码智能体和开发者。

完整设计见 [docs/superpowers/specs/2026-11-26-agent-collab-platform-design.md](docs/superpowers/specs/2026-11-26-agent-collab-platform-design.md)。规范和设计冲突时，先停下来指出冲突，不要自己挑一个。

`CLAUDE.md` 只引用本文件。规则只在这里维护；改了某条规则所描述的做法，就在同一次改动里更新这条规则。

## 参考项目和红线

Baton 的概念、行为和技术路线对齐 Multica。本机有一份它的代码副本（`/Users/pant/Downloads/multica`），只用来**读懂它怎么做**。

- 可以读它的文档、目录结构、接口形状、数据流，据此决定我们怎么做。
- **不得复制**它的源代码、SQL、测试、提示词、界面文案、图标、图片和样式，改写变量名后粘贴也算复制。它的许可证不允许用它的代码做别的品牌的产品。
- 实现一个功能前先用自己的话写清楚行为，再自己写代码。不要开着它的源文件对照着写。
- 我们的界面不沿用它的视觉设计和文案。
- 不在代码、提交信息、文档里出现 Multica 的名字，本节和设计文档的约束一节除外。

## 目录和边界

| 位置 | 职责和约束 |
| --- | --- |
| `server/` | Go 后端。Chi、sqlc、gorilla/websocket、pgx |
| `server/cmd/server` | HTTP 接口、两条 WebSocket、调度 |
| `server/cmd/baton` | 命令行和执行端，同一个可执行文件 |
| `server/cmd/migrate` | 数据库迁移 |
| `server/internal/handler` | 解析请求、鉴权后的入参校验、组织响应。不写业务流程 |
| `server/internal/service` | 跨查询的业务流程和事务 |
| `server/internal/realtime` | 推给用户客户端的 WebSocket |
| `server/internal/daemonws` | 执行端的 WebSocket |
| `server/internal/daemon` | 执行端：认领、准备目录、下发技能和配置、启动 CLI、上报 |
| `server/pkg/agent` | 各 CLI 的适配器 |
| `server/pkg/protocol` | 服务端和执行端之间的消息定义 |
| `server/pkg/db/queries` | 手写 SQL |
| `server/pkg/db/generated` | sqlc 生成，不手改 |
| `server/migrations` | 迁移文件 |
| `packages/core/` | 无界面的逻辑：接口客户端、类型、查询、状态。不引入界面库、`react-dom`、`next/*`，不读 `process.env` |
| `packages/ui/` | 基础组件和样式。不含业务逻辑，不引用 `core` |
| `packages/views/` | 业务页面和业务组件。不定义状态仓库，不引入 `next/*` |
| `apps/web/` | Next.js 路由和布局。框架相关的代码只放这里 |

- 依赖方向：`views → core + ui`。`core` 和 `ui` 互不依赖。
- 请求方向：`router → middleware → handler → service → sqlc 查询 → PostgreSQL`，不跨层调用。
- 执行端的代码不得直接访问数据库。它只通过 `pkg/protocol` 的消息和带令牌的 HTTP 接口与服务端交互，哪怕两者跑在同一台机器上。
- 服务端的代码里不出现某个具体 CLI 的名字或参数。这些只在 `pkg/agent` 和 `internal/daemon` 里。

## 数据和迁移

- PostgreSQL 是唯一的真相。WebSocket 只用来加快通知，客户端和执行端断线重连后都要靠查询校准。
- 所有业务表带 `workspace_id`，所有业务查询按它过滤。第一版只有一个工作区也一样。
- 不建外键，不用级联删除和级联更新。关联关系在应用代码里校验，需要原子性时用事务清理从属数据。
- 负责人是多态的：`assignee_type` 和 `assignee_id` 必须一起解释，可能是成员、智能体或小队。
- 改了 SQL 后运行 `make sqlc` 重新生成。
- 迁移文件只增不改。已经合入的迁移不再编辑，要改就加新的。编号是当前最大值加一。
- 状态、运行状态这类枚举在数据库和命令行里用小写英文（`in_progress`、`queued`），界面上再本地化。

## 锁的顺序

- 同一个事务内按以下顺序获取行锁：`workspaces (1)` → `issue_statuses (2, key asc)` → `workflows (3)` → `projects (4)` → `issues (5, id asc)` → `comments (6, root, replies id asc)` → `attachments (7, id asc)` → `runtimes (8, id asc)` → `agents (9, id asc)` → `skills (10a, id asc)` → `mcp_servers (10b, id asc)` → `runs (11, id asc)`。
- 需要锁后面一类行的代码，不得在取得该锁后再锁前面一类行。新增路径确实需要采用不同顺序时，必须同时加测试，强制复现相关事务的交错执行。
- 更改任务的状态、所属项目或父任务（`parent_id`）、更改项目选用的工作流、更改工作流的步骤，以及每次创建任务，都先锁 `workspaces` 行。只编辑任务普通字段时，先锁该任务行。替换或直接删除描述附件时，再锁相关附件行，无需锁工作区。创建任务可以不锁它引用的父任务行或项目行，因为删除任务和删除项目都先锁工作区行。任何新增的任务删除、项目删除或重设父任务路径都必须先锁工作区行。
- 校验新增或变更的任务负责人和工作流交接人时，完成所有前序锁（含 `bindAttachments` 取得的 `attachments (7)` 锁）后，才按 ID 升序取得 `agents (9)` 的 `FOR SHARE` 锁。
- 任务删除钩子按 `comments (6) → attachments (7) → runs (11) → pins` 执行。删除时在事务内收集待取消的运行 ID，提交后通知执行端。
- 删除事务内运行的 `OnIssueDeleted`、`OnProjectDeleted` 钩子只能在同一个事务内执行数据库操作。评论事务内运行的 `CommentHooks.BindAttachments`、`CommentHooks.OnDeleted` 钩子也只能在同一个事务内执行数据库操作。
- 写入置顶时先锁定请求者在该工作区的成员行（`members`）；创建置顶时，在写入 `pins` 前再用 `FOR SHARE` 锁定唯一一行目标（任务或项目）；已经取得顺序 1–11 中任何行锁的代码路径，不得再锁定 `members` 行。最后才锁定 `pins` 行。删除钩子移除置顶时不锁定 `members` 行。

## 服务端和执行端

- 运行由执行端来认领，服务端不主动推送任务内容。提醒丢了也不能丢任务，轮询是兜底。
- 给每次运行签发的令牌只绑定这一次运行和这个智能体。凡是用运行令牌发来的请求，作者由服务端按令牌判定，不信任请求体里的身份字段。
- 运行令牌只放进子进程的环境变量，不写进提示词、日志、仓库文件或持久配置。
- 执行端写进工作目录的东西（技能、配置）跑完后只清理自己创建的文件，不覆盖也不删除仓库里原有的同名内容。
- 本机 CLI 的配置（MCP 服务的命令、地址、密钥）在执行端合并，不上传。
- 单机和自托管部署信任数据库的静态存储。智能体环境变量值保存在数据库中，公开接口只返回排序后的键名。
- 平台不做沙箱。不要加"权限档位"之类看起来像安全边界、实际挡不住的东西。

## 前端状态

- TanStack Query 管服务端数据。Zustand 管界面状态（筛选、草稿、弹窗、布局）。不把服务端返回的对象存进 Zustand。
- WebSocket 事件用来更新或作废 Query 缓存。
- 工作区范围的查询键包含工作区 ID。
- 接口返回的 JSON 在 `packages/core` 的边界用 zod 解析，不用 `as T` 断言。可选字段给默认值，不认识的枚举值要有兜底。
- 新建、删除这类会跳转页面的操作，等服务端确认后再跳转和清理本地状态。

## 命名和代码

- 标识符、代码注释、提交信息用英文。面向用户的文案用中文，集中放在翻译文件里，不散落在组件中。
- 注释只写不明显的原因和约束，不写"做了什么"，不留过时的计划和事故经过。
- Go：包名小写单词；错误向上返回并带上下文，不吞掉；不在 `handler` 之外读写 HTTP 对象。
- TypeScript：不用 `any`；共享包直接导出 `.ts` / `.tsx` 源文件，由使用它的应用编译。
- 界面优先用 `packages/ui` 里已有的组件，缺了再加，不在业务页面里临时写一份。

## 开发和验证

命令以 `Makefile` 和各包的 `package.json` 为准。下面是约定好的入口，搭骨架时按此实现：

| 范围 | 命令 |
| --- | --- |
| 起停本地环境（数据库、服务、网页） | `make up`、`make status`、`make down` |
| 数据库迁移 | `make migrate-up`、`make migrate-down` |
| 重新生成 sqlc | `make sqlc` |
| Go 后端 | `make test` |
| 前端 | `pnpm typecheck`、`pnpm lint`、`pnpm test` |
| 端到端 | `pnpm exec playwright test` |
| 提交前全量检查 | `make check` |

迭代时先跑最窄的那一项，风险大时再扩大范围。汇报时如实写明跑了什么、没跑什么，以及失败的输出。

## 测试

- 测试和实现放在一起：Go 测试在 `server/`，共享逻辑在 `core`，共享组件在 `views`，端到端在 `e2e/`。
- 一种行为只在一层测。解析和状态矩阵用纯函数测试，组件测试只管接线、可访问性和主流程。
- 修行为上的 bug 前，先写一个会失败的回归测试。
- 这些逻辑必须有自动化测试：工作流交接、@ 路由、小队协作的上限、运行的状态流转和重试、运行令牌的权限。
- 默认的测试不得查找或执行机器上真实安装的智能体 CLI。用测试自己创建的假可执行文件。
- 真实 CLI 的冒烟测试用构建标签隔开，并且只在环境变量 `BATON_RUN_REAL_AGENT_SMOKE=1` 时运行。没有得到明确许可不要跑，它会花钱。
- 用数据库的测试只断言自己造的数据，不断言全表的总数。

## 改动和交付

- 改动保持聚焦，沿用仓库里已有的写法。
- 不为想象中的极端情况加复杂度。确实需要时，先向用户说明具体会怎么坏、多大可能、要付出多少复杂度，得到同意再做。
- 没有被要求时，不加内部兼容层、双写、回退路径。
- 设计文档第 6 节列为"不做"的东西不要顺手做，但也不要把路堵死（比如去掉 `workspace_id`）。
- 用户可见的行为、设置、默认值变了，在同一次改动里更新相关文档。
- 提交用约定式提交（`feat:`、`fix:`、`docs:` 等），一次提交只做一件事。只在用户要求时提交和推送。
- 先设计后动手：新的模块或跨层的改动，先把方案讲清楚并得到确认，再写代码。
