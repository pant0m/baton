# 仓库规范

接力（Baton）是一个让人和智能体在任务上协作的平台：任务在工作流的各个状态之间交接，每一步由人、智能体或小队接手。本文件适用于在这个仓库里工作的所有编码智能体和开发者。

完整设计见 [docs/architecture/design.md](docs/architecture/design.md)，架构治理与决策记录见 [docs/architecture/governance-ledger.md](docs/architecture/governance-ledger.md)。规范和设计冲突时，先停下来指出冲突，不要自己挑一个。

`CLAUDE.md` 只引用本文件。规则只在这里维护；改了某条规则所描述的做法，就在同一次改动里更新这条规则。

## 目录和边界

| 位置 | 职责和约束 |
| --- | --- |
| `server/` | Go 后端。Chi、sqlc、gorilla/websocket、pgx |
| `server/cmd/server` | HTTP 接口、两条 WebSocket、调度 |
| `server/cmd/baton` | 命令行和执行端，同一个可执行文件 |
| `server/cmd/migrate` | 数据库迁移 |
| `server/internal/buildinfo` | 构建版本号与语义化版本比较（服务端、CLI、执行端共用） |
| `server/internal/mailer` | 验证码邮件外发适配器（SMTP / Resend HTTPS，未配置时回退日志） |
| `server/internal/handler` | 解析请求、鉴权后的入参校验、组织响应。不写业务流程 |
| `server/internal/service` | 跨查询的业务流程和事务 |
| `server/internal/realtime` | 推给用户客户端的 WebSocket |
| `server/internal/daemonws` | 执行端的 WebSocket |
| `server/internal/daemon` | 执行端：认领、准备目录、下发技能和配置、启动 CLI、上报 |
| `server/internal/archtest` | 用 Go 测试检查分层、引擎无关、路径 ID 解析、子进程入口和前后端常量一致 |
| `server/pkg/agent` | 引擎注册表、安全（密钥解码、输出脱敏）和各 CLI 适配器（`pi`、`claude`、`codex`、`grok`、`praisonai`） |
| `server/pkg/agent/catalog` | 构造每个引擎的适配器，唯一同时引用所有适配器的包 |
| `server/pkg/agent/internal/cliproc` | 启动和管理 CLI 子进程的唯一入口 |
| `server/pkg/protocol` | 服务端和执行端之间的消息定义，含规范的运行事件和回复重建 |
| `server/pkg/db/queries` | 手写 SQL |
| `server/pkg/db/generated` | sqlc 生成，不手改 |
| `server/pkg/db/pgconv` | pgx 类型和 Go 类型之间的转换 |
| `server/migrations` | 迁移文件和迁移守卫测试 |
| `packages/editor/` | 文档编辑器结构、Markdown 转换和按块合并。在浏览器和 Node 中共用，不依赖界面包 |
| `packages/core/` | 无界面的逻辑：接口客户端、类型、查询、状态。不引入界面库、`react-dom`、`next/*`，不读 `process.env` |
| `packages/ui/` | 基础组件和样式。不含业务逻辑，不引用 `core` |
| `packages/views/` | 业务页面和业务组件，按功能分目录。不定义状态仓库，不引入 `next/*` |
| `packages/views/shared` | 多个功能共用的业务组件和工具（成员与智能体显示、错误文案、加载反馈、Markdown） |
| `packages/views/platform` | 应用接线：接口、导航、登录态、工作区、实时连接、主题 |
| `packages/views/i18n/catalog` | 全部界面文案，按领域分片，通过 `t()` 读取 |
| `apps/collab/` | 可选的单实例文档实时协作服务，复用 `@baton/editor` 的 Markdown 与块模型，通过 Go 内部接口落库 |
| `apps/web/` | Next.js 路由和布局。框架相关的代码只放这里 |
| `apps/desktop/` | Electron 桌面客户端。Vite 单页渲染层复用 `@baton/views`；Electron 主进程负责本机回环桥接代理、内置零命令行 `baton daemon` 守护进程生命周期、原生系统通知、系统托盘与 `electron-updater` 自动更新 |
| `deploy/` | 一键生产环境容器编排（`docker-compose.prod.yml`、`Caddyfile` 与 `.env.prod.example`，配合根级多阶段 `Dockerfile`） |

- 依赖方向：`views → core + ui + editor`。`core` 和 `ui` 互不依赖。
- `packages/views` 内：功能目录可以引用 `shared`、`platform`、`i18n`。这三层只能按 `shared → platform → i18n` 向下引用，不得引用功能目录或包入口 `index.ts`。两个功能都要用的代码移进 `shared`，功能目录之间不得互相循环引用。
- 请求方向：`router → middleware → handler → service → sqlc 查询 → PostgreSQL`，不跨层调用。
- 执行端的代码不得直接访问数据库。它只通过 `pkg/protocol` 的消息和带令牌的 HTTP 接口与服务端交互，哪怕两者跑在同一台机器上。
- 服务端和执行端的代码里不出现某个具体 CLI 的名字或参数，这些只在 `pkg/agent` 里。`internal/daemon` 和 `internal/cli` 只通过 `pkg/agent` 和 `pkg/agent/catalog` 泛化地使用引擎，由 `archtest` 检查。

## 数据和迁移

- 对话创建后固定 `chats.agent_id`。在智能体详情修改 `runtime_id` 后，新回合使用新运行时。迁移 055 按对话或任务、智能体及运行时分别保存原生会话和同步水位。切回先前的运行时时，按消息或评论的来源运行补齐其他运行时产生的内容。

- PostgreSQL 是唯一的真相。WebSocket 只用来加快通知，客户端和执行端断线重连后都要靠查询校准。
- 所有业务表带 `workspace_id`，所有业务查询按它过滤。第一版只有一个工作区也一样。
- 不建外键，不用级联删除和级联更新。关联关系在应用代码里校验，需要原子性时用事务清理从属数据。
- 负责人是多态的：`assignee_type` 和 `assignee_id` 必须一起解释，可能是成员、智能体或小队。
- 改了 SQL 后运行 `make sqlc` 重新生成。
- 迁移文件只增不改。已经合入的迁移不再编辑，要改就加新的。编号是当前最大值加一。
- 状态、运行状态这类枚举在数据库和命令行里用小写英文（`in_progress`、`queued`），界面上再本地化。

## 锁的顺序

- 同一个事务内按以下顺序获取行锁：`workspaces (1)` → `issue_statuses (2, key asc)` → `workflows (3, id asc)` → `projects (4, id asc)` → `issues (5a, id asc) / chats (5b, id asc)` → `labels (6, id asc)` → `comments (7, root, replies id asc)` → `attachments (8, id asc)` → `runtimes (9, id asc)` → `squads (10, id asc)` → `agents (11, id asc)` → `skills (12a, id asc) / mcp_servers (12b, id asc) / plugins (12c, id asc)` → `runs (13, id asc)` → `run_inputs (14, id asc)` → `peer_asks (15, id asc)`。
- 取得后序锁后不得回头取得前序锁。`issues (5a)` 与 `chats (5b)` 互斥，每个运行和运行令牌只能绑定其中一种范围，由数据库 CHECK 保证。校验小队及其队长、成员时，先按 ID 升序锁定所有涉及的小队，再按 ID 升序锁定所有涉及的智能体。
- 更改任务的状态、所属项目或父任务（`parent_id`）、更改项目选用的工作流、更改工作流的步骤，以及每次创建任务，都先锁 `workspaces` 行。进入或离开小队指派也先锁工作区。若先锁了任务才发现原负责人是小队，回滚后从工作区锁重新开始。只编辑任务普通字段时，先锁该任务行。描述附件的绑定、替换或删除先于小队和智能体锁，单独替换或删除附件时无需锁工作区。创建任务可以不锁它引用的父任务行或项目行，因为删除任务和删除项目都先锁工作区行。任何新增的任务删除、项目删除或重设父任务路径都必须先锁工作区行。
- 创建或更新任务时，先取得任务锁（创建任务时是工作区锁及随后的状态、工作流、项目锁），再按 ID 升序用 `FOR SHARE` 锁定请求的标签（`labels`），然后才绑定附件、锁定小队和智能体，并在持有标签锁时写入 `issue_labels`。删除标签先删除 `labels` 行，再在同一事务中删除该标签的 `issue_labels` 行，全程不锁任务行。
- 校验新增或变更的任务负责人和工作流交接人时，完成所有前序锁（含 `bindAttachments` 取得的附件锁）后，按顺序用 `FOR SHARE` 锁定小队和智能体。工作流创建和更新在 `prepareSteps (2)` 及项目与任务的映射变更（`4 → 5a`）之后才取得交接人锁。
- `Comment.Create` 先用 `LockIssueForWrite` 取得任务的 `FOR UPDATE` 锁，以锁定后读取的状态、负责人和项目为准。随后锁定评论根与回复并绑定附件，再锁定所有相关小队和智能体。会修改队列的接收者一开始就用 `FOR UPDATE`，只读校验用 `FOR SHARE`。把来访令牌对应的运行与所有接收者的活跃及排队运行合并，按 ID 升序加锁，在已持有的运行锁下重新校验令牌。随后按 ID 升序处理 `run_inputs`，使用已锁定的行处理排队、取消及合并。
- `Squad.Archive` 按 `workspaces → workflows → issues → squads → agents → runs` 加锁，在同一事务中转移任务和工作流步骤并处理排队运行。`Squad.Update` 也在持有小队和智能体锁时处理受影响的排队运行。
- `Agent.Archive` 只按 `agents → runs → run_inputs` 加锁，取消未完成的任务和聊天运行，撤销令牌，并将待处理输入标为 `failed`（`failure_reason = 'agent_archived'`）。归档过程中不回锁任务、聊天或小队，也不触发聊天补发或小队失败升级。
- `Run.Claim` 按 `runtimes → agents → runs` 加锁，不锁任务、聊天或小队。小队更新和归档负责处理受影响的排队运行，执行包在 `RepeatableRead` 下重新校验小队及成员资格。`Run.StartRun`、`HeartbeatRun`、`AppendEvents`、`ReportUsage` 和 `PutSession` 按 `runtimes → runs` 加锁。
- 执行端上报工作目录等待时按 `runtimes → runs` 加锁，并在锁内校验连接代次。执行端更换代次时，注册事务按 `workspaces → runtimes → runs (id asc)` 清除旧代次的等待标记。
- `Runtime.Delete`（`DELETE /api/runtimes/{id}`）按 `runtimes → agents → runs` 加锁：先用 `FOR UPDATE` 锁定运行时行并在锁内重新判断在线状态，再按 ID 升序锁定绑定它的所有智能体（含已归档），最后检查并清理运行的 `runtime_id`。仍在线或存在已认领、运行中的运行时拒绝删除。不锁任务、聊天或小队。
- `Run.AckRunInput` 先无锁读取运行的不可变范围。聊天输入确认为 `failed` 时，按 `chats → runtimes → agents → runs → run_inputs` 加锁并重新校验。其他确认按 `runtimes → runs → run_inputs` 加锁。
- `Run.FinishRun` 与 `RunSweeper` 共用按范围处理的终结逻辑。任务运行按 `workspaces → issue_statuses (todo) → issues → runtimes → squads → agents → runs → run_inputs` 加锁。若可能重排 `todo` 列，按 ID 将该列任务纳入任务锁集合。存在小队时锁定小队，并将失败智能体和小队队长纳入智能体锁集合。聊天运行按 `chats → runtimes → agents → runs → run_inputs` 加锁。
- 聊天发送、停止、归档、恢复和删除按 `chats → agents (发送时) → runs → run_inputs` 加锁。聊天删除在同一事务中清理从属数据并记录取消目标和所有者，提交后通知执行端和所有者。
- 成员从私聊发布任务时，在已有的工作区与状态锁之后锁定来源对话，再绑定标签、执行者并创建任务。来源消息的回执和新任务在同一事务中提交，公开任务事件只携带任务字段。
- 人工验收沿用任务移动的工作区锁，轮次、交付快照、决定与交接在同一事务内写入。流程批量变更也要校验未决轮次，使失效的审批留在历史中。任务删除时同时清理审核轮次。交付验收人使用无锁成员查询。将草稿 PR 标为可评审时，先在工作区锁内认领轮次并提交，再调用执行端，最后重新取得工作区锁核对认领标识和 PR 集合。执行端在验收中只读本机目录和引用。
- 任务删除钩子按 `comments → attachments → runs → run_inputs → pins` 执行，并删除任务的小队交接记录。删除时在事务内收集待取消的运行 ID，提交后通知执行端。
- 创建、增删任务依赖先锁 `workspaces`。依赖编辑随后锁等待方任务，并在工作区锁内校验依赖图。任务删除在同一事务清理两端的依赖。状态变更、删除及解除依赖提交后检查暂缓启动，按等待方任务 ID 升序逐个开启事务，按 `workspaces → issues → squads → agents → runs` 加锁，重新校验条件后消费暂缓标记并入队。运行清扫按同一顺序补做。
- 删除事务内运行的 `OnIssueDeleted`、`OnProjectDeleted` 钩子只能在同一个事务内执行数据库操作。评论事务内运行的 `CommentHooks.BindAttachments`、`CommentHooks.OnDeleted` 钩子也只能在同一个事务内执行数据库操作。
- 写入置顶时先锁定请求者在该工作区的成员行（`members`）。创建置顶时，在写入 `pins` 前再用 `FOR SHARE` 锁定唯一一行目标（任务或项目）。已经取得顺序 1–12 中任何行锁的代码路径，不得再锁定 `members` 行。最后才锁定 `pins` 行。删除钩子移除置顶时不锁定 `members` 行。
- 创建保存视图（`issue_views`）时先锁定请求者的成员行（`members`），项目页视图随后用 `FOR SHARE` 锁定该项目行，再统计数量并写入。这条路径和置顶一样，不得在已取得顺序 1–12 中任何行锁之后再锁 `members`。更新视图只锁该视图行。项目删除钩子在删除事务内移除该项目的视图，不锁 `members` 行。

## 服务端和执行端

- 运行由执行端来认领，服务端不主动推送任务内容。提醒丢了也不能丢任务，轮询是兜底。
- 给每次运行签发的令牌只绑定这一次运行和这个智能体。凡是用运行令牌发来的请求，作者由服务端按令牌判定，不信任请求体里的身份字段。
- 运行令牌只放进子进程的环境变量，不写进提示词、日志、仓库文件或持久配置。
- 执行端写进工作目录的东西（技能、配置）跑完后只清理自己创建的文件，不覆盖也不删除仓库里原有的同名内容。
- 本机 CLI 的配置（MCP 服务的命令、地址、密钥）在执行端合并，不上传。
- 单机和自托管部署信任数据库的静态存储。智能体环境变量值保存在数据库中，公开接口只返回排序后的键名。
- 不做应用层伪沙箱：不要加命令黑名单或"权限档位"之类看起来像安全边界、实际挡不住的东西；主机级执行隔离统一通过 `docker_worktree` 容器级边界或操作系统账户实现。
- 请求参数校验失败在所有接口都返回 HTTP 400，错误码只有一个 `"validation"`，出错字段放在 `field`。不再使用 `"validation_error"`，前后端都不接受它作为别名。
- `baton` 命令行的退出码是给脚本和智能体的契约，含义不能改，定义在 `internal/cli/exit.go`：`0` 成功、`1` 通用/网络/冲突/服务端错误、`2` 命令行用法或 `400 validation` 参数错误、`3` 未登录或 `401`/`403` 鉴权权限错误、`4` `404` 资源不存在。新的错误按这五类归类，不要新增退出码。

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

## 自动守护的约束

下面这些约束由测试或 lint 强制，`make check` 会跑到。改动触发失败时修代码，不要放宽检查。

- 迁移：`migrations/schema_guardrails_test.go` 断言 `036_drop_usage_budget_fk` 之后 `pg_constraint` 里没有任何外键，静态检查迁移 SQL 不声明外键、编号成对连续，并用 SHA-256 校验清单锁定已合入的迁移，改了旧迁移会失败。
- 运行事件：`037_normalize_run_events` 把 PostgreSQL 里历史 `run_events` 行改写为规范的 `RunEvent` 载荷，并加上 `run_events_kind_check` 约束。Go 和 TS 两端只读写规范 `RunEvent`，引擎方言只在 `pkg/agent/*` 的适配器里翻译，其他地方没有任何旧方言兼容分支；`@baton/core` 的 `normalizeRunEvent` 把不符合规范的事件原样归为 `other`。
- 锁的顺序：`internal/testutil/lockorder.go` 给所有用数据库的测试挂上 `pgx.QueryTracer` 和 `BatchTracer`，从 `SELECT ... FOR`、`UPDATE`、`DELETE` 解析出加锁的表，按"锁的顺序"一节的表顺序（14 级）检查每个事务只向后加锁、同级互斥表（`issues`/`chats`、`skills`/`mcp_servers`）不同时加锁，`members` 只能在任何有序表之前加锁。它只看表级顺序：同一张表内按 `id asc` 加锁、同表重复加锁以及同一事务刚 `INSERT` 的表随后 `UPDATE`/`DELETE` 仍靠代码评审。
- 请求体：浏览器路由默认用 `DisallowUnknownFields` 严格解析 JSON，未知字段返回 400。执行端协议路由 `/api/daemon/*`（含 `/api/daemon/runs/*` 的运行回调），以及命令行和运行令牌会写的 `actor` 路由（创建、更新、移动任务，发评论，续期令牌）显式挂 `allowUnknownJSONFields` / `dropUnknownJSONFields`，忽略新版客户端多出的字段。新增这类路由要说明为什么需要放宽。
- 前端 ESLint：`baton/package-imports`（包间依赖方向）、`no-view-cache-mutation`（`views` 不直接改 Query 缓存）、`no-cjk-outside-i18n`（中文只在文案目录，`apps/desktop/src` 同样强制检查）、`no-raw-run-event-dialect`（`packages/core` 和 `packages/views` 的源码和测试都不得出现引擎方言字段 `assistantMessageEvent`、`toolCallId`、`tool_use_id`、`toolName`，属性访问、对象字面量键、解构和类型成员都算）、`no-legacy-validation-code`（`packages/**`、`apps/web` 和 `apps/desktop` 不得出现字符串 `"validation_error"`）、`shared-view-boundaries`（"目录和边界"里的 `views` 分层，含 `import()` 类型引用）、`clipboard-access`（剪贴板只经 `useCopy` / `CopyButton`）。
- 引用环：`scripts/eslint-boundaries.test.mjs` 解析 `packages/core`、`packages/ui`、`packages/views` 全部非测试文件的引用，断言文件之间和 `packages/views` 功能目录之间都没有循环引用。
- 回复重建：`packages/core` 的 `reconstructChatStream` 与 `pkg/protocol` 的 `ReconstructAssistantText` 用同一套规则拼接回复，两边的测试共用 `server/pkg/protocol/testdata/runevent_cases.json`。
- 工具链：Node.js 不低于 22（根 `package.json` 的 `engines`）。

## 开发和验证

命令以 `Makefile` 和各包的 `package.json` 为准。下面是约定好的入口，搭骨架时按此实现：

| 范围 | 命令 |
| --- | --- |
| 起停本地环境（数据库、服务、网页） | `make up`、`make status`、`make down` |
| 拉取更新、迁移数据库并重编重启本地服务 | `make update` |
| 数据库迁移 | `make migrate-up`、`make migrate-down` |
| 重新生成 sqlc | `make sqlc` |
| 构建多平台 CLI、桌面端与发布产物 | `make cli-dist`（构建 6 平台 CLI 分发包）、`make desktop-build`（构建桌面端渲染层与主进程）、`make desktop-dist`（打包桌面端安装器）、`make release-dist`（构建全平台发布产物与校验清单） |
| Go 后端 | `make test` |
| 前端 | `pnpm typecheck`、`pnpm lint`、`pnpm test`（含 `pnpm test:lint-rules`、`pnpm test:fake-clis`） |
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
