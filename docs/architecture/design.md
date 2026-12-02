# 接力（Baton）系统与产品设计规范

接力（Baton）是一个面向开发者与团队的人机协同工作流平台：任务在结构化工作流的各个状态之间流转交接，每一棒可以由工作区成员、单个编码智能体（Pi、Claude Code、Codex、Grok，以及搭配本地 `Ollama` / `vLLM` / `LM Studio` 离线模型的 PraisonAI）或 4 种模式的智能体小队接手推进，并通过人工验收门禁、Git Worktree / Docker 容器沙箱隔离以及 Baton Ship 自动 Draft PR 与 CI 修复闭环完成可审计的工程交付。

相关架构决策与自动化守卫规则请参阅 [架构治理与 ADR 记录](governance-ledger.md) 及仓库根目录下的 [AGENTS.md](../../AGENTS.md)。

---

## 1. 设计目标与核心理念

### 1.1 工作流驱动的人机接力协作
Baton 不把智能体局限于一次性的聊天气泡，而是将智能体作为工作区的一等协作者纳入看板、项目、前置依赖、工作流步骤交接和评论 `@` 路由之中：
- **多态责任主体**：任务负责人（`assignee_type` + `assignee_id`）统一支持成员（`member`）、智能体（`agent`）与小队（`squad`）。
- **可编排流转与门禁**：工作流定义每个状态步骤的默认接手人与交接指令；任务进入对应步骤时自动交接并按条件触发运行，关键节点由人工验收门禁（支持网页签署或签名入站 Webhook 审批）把关，确保自动执行与人类决策闭环衔接。
- **双轨交互与 IDE 直连**：既支持公开、可追溯、带完整上下文回执与单文件离线回放导出的任务运行，也支持仅创建者可见的 1 对 1 智能体私密对话、全局非模态快捷对话浮窗（私聊结论可一键转化为正式任务）以及 `baton mcp` 双向 IDE 协议接入。

### 1.2 服务端与执行端彻底解耦
Baton 将**协作编排面（Baton Server + Web / Desktop）**与**代码执行面（`baton daemon`）**分离：
- 同一个工作区可以同时接入任意多台开发机、工作站或远程服务器，每台机器运行轻量级 `baton daemon`（或使用内置守护进程的 Baton Desktop 桌面客户端）并主动向服务端发起出站 HTTP / WebSocket 连接，客户端机器无需暴露任何公网入站端口。
- 即使执行端与服务端部署在同一台宿主机上，`baton daemon` 也绝不直接访问 PostgreSQL，所有状态同步、认领、流式事件上报与用量回传均严格通过 `pkg/protocol` 消息契约与带令牌的 HTTP 接口完成。
- 服务端与执行端共享引擎无关的调度管线，所有具体编码 CLI（`pi`、`claude`、`codex`、`grok`、`praisonai`）的命令行参数、流式方言解析与鉴权状态探测均收敛在 `server/pkg/agent` 适配器层内。

### 1.3 平台零模型密钥托管
Baton 服务端**不托管、不存储、不中转**任何大模型供应商的 API Key、OAuth 订阅令牌或推理请求：
- 模型推理凭证与本地开源模型推理服务（`Ollama`、`vLLM`、`LM Studio`）完全保留在执行端所在机器的本地环境与各编码 CLI 自有的凭据存储中。
- 在线检测供应商与订阅状态（`providers.status`）时，执行端仅在本地调用对应 CLI 的只读状态命令，只向服务端回传就绪布尔值、认证方式类别、原因代码、到期时间与可用模型数，绝不上传密钥原文、令牌或本地配置文件内容。
- 工作区与智能体的环境变量及 MCP 密钥仅在服务端静态存储供授权下发，所有面向浏览器与公开 API 的响应只返回排序后的键名列表和脱敏摘要。

### 1.4 真实系统级隔离边界（容器沙箱，不做应用层伪黑名单）
Baton 拒绝在应用层堆砌看似安全、实则可被子进程一行脚本轻易绕过的命令字符串黑名单或伪“权限档位”，而是提供真实的操作系统与容器级隔离机制：
- **项目资源级容器沙箱（`docker_worktree`）**：除宿主机串行（`in_place`）与 Git Worktree 并行（`worktree`）外，支持将独立 Git Worktree 挂载进一次性非特权 Docker 容器沙箱执行，将不可信仓库测试、依赖构建与文件系统写入限制在隔离容器与工作树内。
- **宿主机级最小权限部署**：部署者亦可将整个 `baton daemon` 运行在专用的操作系统账户、容器或独立虚拟机中，并通过 `--browse-root` 显式限定网页可浏览绑定的目录树范围。
- **一次性运行级鉴权**：每次智能体运行仅获得绑定当前运行与当前智能体身份的短期 `BATON_RUN_TOKEN`，仅通过子进程环境变量传入，不写入提示词、日志、仓库文件或持久化配置；运行结束或取消后令牌立即失效。

---

## 2. 技术架构与模块边界

```mermaid
flowchart LR
  subgraph Client["客户端与交互层"]
    Web["Web 应用 (Next.js 16 / @baton/views)"]
    Desktop["Baton Desktop (Electron + 内置守护桥)"]
    CLI["baton CLI / baton mcp (终端与 IDE 桥接)"]
  end

  subgraph Edge["生产网关层 (可选一键栈)"]
    Caddy["Caddy 2 (自动 HTTPS / HTTP 与 WS 反代)"]
  end

  subgraph Server["Baton 服务端 (Go 1.27)"]
    API["Chi HTTP Router + Strict JSON + SSO / Session"]
    WS["双通道 WebSocket (Realtime / DaemonWS)"]
    Svc["Service 业务编排与 14 级事务锁"]
    Notify["SMTP / Resend 邮件 · Slack / 飞书 / TG / HMAC Webhook"]
    DB[("PostgreSQL 17 (sqlc / pgx)")]
    Dist["多平台 CLI 托管 (/api/cli/*)"]
  end

  subgraph Worker["多机执行端 (baton daemon)"]
    Daemon["认领 · 预算/死循环护栏 · Baton Ship · 平滑自更新"]
    Engines["CLI 引擎适配层 (Pi · Claude Code · Codex · Grok · PraisonAI)"]
    WT["三级目录隔离 (in_place / Git Worktree / Docker Worktree)"]
  end

  Web <--> Caddy
  Desktop <--> Caddy
  Caddy <-->|"HTTP REST + /api/realtime + /api/daemon/ws"| API
  Web <--> WS
  CLI <-->|"HTTP REST (Session / API Token / Run Token)"| API
  CLI -.->|"baton update"| Dist
  API --> Svc --> DB
  Svc --> Notify
  WS <--> Svc
  Daemon <-->|"出站 /api/daemon/ws + HTTP 轮询兜底"| API
  Daemon -.->|"空闲排空自动更新"| Dist
  Daemon --> Engines --> WT
```

### 2.1 后端架构（`server/`）
- **核心技术栈**：Go 1.27、Chi 路由、`sqlc` 类型安全 SQL 生成、`pgx/v5` 连接池与事务、`gorilla/websocket`、PostgreSQL 17。
- **严格单向分层**：请求严格沿 `router → middleware → handler → service → sqlc 查询 → PostgreSQL` 流动。`handler` 只负责鉴权后的入参校验、路径 UUID 解析与响应序列化（校验错误统一返回 HTTP 400 与错误码 `"validation"`）；跨查询业务流程与事务一致性全部收口于 `service`。
- **无外键与确定性行锁顺序**：PostgreSQL 是唯一真相源。所有业务表均携带 `workspace_id`；数据库不声明外键与级联删除，关联完整性与级联清理由 `service` 在同一事务中按固定的单调表锁顺序执行，并由测试期 `pgx.QueryTracer` 自动断言无逆序加锁。
- **单二进制 CLI、MCP 桥接与执行端（`server/cmd/baton`）**：同一个 `baton` 可执行文件同时承载面向用户/智能体的命令行工具（`internal/cli`，具备稳定的 `0`/`1`/`2`/`3`/`4` 退出码契约）、基于标准输入输出的双向 MCP 服务（`baton mcp serve` / `baton mcp connect`）以及后台执行端守护进程（`internal/daemon`），共用 `server/internal/buildinfo` 的构建版本号与语义化版本比较逻辑。
- **统一子进程与规范化事件契约**：所有编码 CLI 子进程统一经 `server/pkg/agent/internal/cliproc` 启动与回收；各引擎的流式输出在 `pkg/agent/*` 适配器内即时翻译为规范的 `protocol.RunEvent` 落库（由数据库 `run_events_kind_check` 约束守卫），前后端使用同一套分段拼接规则重建助手回复文本。

### 2.2 前端与桌面端架构（`apps/web`、`apps/desktop` 与 `packages/*`）
- **Monorepo 分包边界**：
  - `packages/core`（`@baton/core`）：纯逻辑层，包含 API 客户端、Zod 边界校验解析、TanStack Query 查询键与缓存失效配方、Zustand 纯界面状态仓库以及 `RunEvent` 规范化与回复流重建；不引入任何 UI 组件、`react-dom` 或 `next/*`，不直接读取 `process.env`。
  - `packages/ui`（`@baton/ui`）：通用基础视觉组件、弹窗生命周期与复制反馈原语；不含业务逻辑，与 `@baton/core` 互不依赖。
  - `packages/views`（`@baton/views`）：按业务领域拆分的页面与复合视图组件；内部共享层严格遵守 `shared → platform → i18n` 单向依赖，所有用户可见中文文案集中于 `i18n/catalog` 并通过类型安全的 `t()` 读取。
  - `apps/web`：Next.js 16 App Router 路由壳层、静态资源与 `/api/*` 反向代理，所有 Next.js 框架相关代码仅保留在此包。
  - `apps/desktop`（`@baton/desktop`）：跨平台 Electron 桌面客户端，100% 复用 `@baton/views`，提供本机回环反向代理桥、多服务端动态切换、系统原生通知、系统托盘、`safeStorage` 加密令牌托管与零命令行内置 `baton daemon` 守护监管。
- **状态职责分离**：服务端状态统一交由 TanStack Query 管理，`/api/realtime` WebSocket 事件仅在 `@baton/core` 配方层触发缓存更新或失效，断线重连后自动重新查询校准；Zustand 仅管理筛选条件、未发送草稿、抽屉开关与布局折叠等纯客户端状态。

---

## 3. 领域模型

### 3.1 工作区、团队身份认证、设备会话与通知集成
- **工作区（`workspaces`）**：租户与数据隔离的顶层边界，定义唯一网址标识（slug）、任务编号前缀（如 `BAT-1`）及角色权限（所有者、管理员、普通成员）。新建工作区提供交互式三步快速上手引导卡片（1. 连接执行电脑 → 2. 创建或一句话生成智能体 → 3. 指派首个任务）。
- **生产级认证与单点登录（Auth & SSO）**：
  - 支持可插拔邮件验证码网关（`log` 本地日志、`smtp` 标准邮件中继、`resend` HTTP API）；
  - 原生内置 **GitHub OAuth** 与 **通用 OpenID Connect（OIDC）** 单点登录（适配 Okta、Google Workspace、Keycloak、Azure Entra ID 等身份源）及邮箱/域名白名单准入控制。
- **服务端可撤销设备会话（`user_sessions`）**：浏览器登录会话在服务端持久化设备元数据（IP、User-Agent、创建时间与最近活跃时间），支持用户随时查看活跃设备并单点或全局撤销会话；撤销后立即拒绝后续请求并主动断开该会话对应的实时 WebSocket 连接。
- **团队通知与双向 Webhook**：工作区支持配置 **Slack、飞书（Feishu）、Telegram** 及 **HMAC-SHA256 签名通用 Webhook**，推送运行终态与人工待审事件，并支持通过签名校验的入站 Webhook 动作直接批准或退回人工验收门禁。

### 3.2 项目、三级本地目录隔离与 Baton Ship
- **项目（`projects`）**：归集一组任务、自定义工作流与代码资源。每个项目可关联远端 Git 仓库（指定分支或提交），并绑定一个或多个执行端机器上的本地目录资源，按需选择 **原地修改（`in_place`）**、**Git Worktree 并行隔离（`worktree`）** 或 **Docker 容器沙箱隔离（`docker_worktree`）**，同时支持按资源开启 **Baton Ship（`auto_pr`）** 自动完成 Diff 密钥扫描与 GitHub / GitLab Draft PR 交付。

### 3.3 任务、子任务、前置依赖与保存视图
- **任务（`issues`）**：核心协作单元，具备工作区内递增编号、Markdown 描述与评论、多态负责人、优先级、彩色标签（`labels`）、个人置顶（`pins`）、父子任务层级（`parent_id`）及描述附件乐观并发版本号（`revision`，冲突返回 `409 stale_revision`）。
- **前置依赖图（Issue Dependencies）**：支持为任务配置一个或多个前置等待任务，写入时在工作区锁下执行有向无环（DAG）校验。存在未完成前置依赖时，指派或工作流交接触发的自动运行进入暂缓（held）状态（显式 `@` 评论与运行追加输入仍正常响应）；当所有前置任务全部完成或被移除后，系统自动消费暂缓标记并入队一次「前置完成」运行。
- **保存视图（`issue_views`）**：支持将任务总览页或单项目页的筛选条件、看板/列表布局与显示列保存为「我的视图」或「共享给工作区的视图」。视图只持久化查询条件而不冻结结果，任务页与各项目页的视图命名空间彼此独立；引用的标签、状态或成员被删除后自动优雅忽略并提示。

### 3.4 状态库、自定义工作流与人工验收门禁
- **状态库（`issue_statuses`）**：工作区维护统一的状态池，归属于待规划（`backlog`）、待处理（`todo`）、进行中（`in_progress`）、已完成（`done`）、已取消（`canceled`）等标准分类。处于 `backlog` 状态的任务不会自动触发智能体运行。
- **自定义工作流（`workflows`）**：工作区可定义多套工作流并分配给不同项目。每个工作流从状态库选取有序步骤，并可为任意步骤配置自动交接目标（成员、智能体或小队）及步骤专属交接指令。切换项目工作流时，若原状态不在新流程中，系统要求显式指定迁移目标状态。
- **人工验收门禁（Review Gates）**：在由指定工作区成员负责的工作流步骤上，可开启「需要此成员人工验收」并填写验收标准。
  - 任务移入验收步骤时（无论网页拖动、状态切换或智能体执行 `baton issue status ... --review-summary / --review-comment`），系统冻结当前验收标准、交付说明或指定交付评论的版本快照，生成待审轮次并呈现在审核人的「待我审核」收件箱（同时触发桌面端原生通知与工作区外部 Webhook）。
  - 审核人核对快照与运行署名记录后签署「通过」或「退回」；未获当前工作流有效签署的任务不得直接标记为已完成或跨项目绕过验收门禁。

### 3.5 智能体、单次运行护栏、运行时与供应商状态
- **运行时（`runtimes`）**：代表某台客户端机器上的某一种编码 CLI 实例。单台机器上的 `baton daemon` 启动时可自动探测并同时注册 `pi`、`claude`、`codex`、`grok`、`praisonai` 五类运行时，持续上报心跳、CLI 版本、并发上限与并行隔离能力。支持实时查询本地模型列表与供应商凭据/本地推理端就绪状态，也支持管理员安全清理已离线的历史运行时。
- **智能体与单次运行执行护栏（`agents` & `daemon/guardrails.go`）**：智能体绑定指定运行时（也可暂不绑定）、模型 ID、思考级别、系统指令、并发上限、环境变量、技能集合与私有 MCP 服务，并内置两道执行端实时安全护栏：
  - **单次运行硬预算（`max_run_tokens` / `max_run_cost_usd`）**：`BudgetTracker` 按 `(provider, model)` 实时累计单次运行的 Token 消耗与美元费用，一旦超出任一硬上限立即终止子进程并以 `run_budget_exceeded` 标记失败。
  - **死循环自动纠偏与熔断（`doom_loop_protection`，默认开启）**：`DoomLoopDetector` 实时计算 `tool_start` 工具名与规范化参数哈希，捕获连续 **4 次相同调用（`A,A,A,A`）** 或连续 **3 轮交替调用（`A,B,A,B,A,B`）**。首次触发时，对支持实时引导的引擎（Pi、Claude Code）自动注入一次纠偏指令并重置观察窗口；若再次陷入死循环（或引擎不支持中途注入），则立即终止运行并标记 `run_doom_loop`。

### 3.6 四种小队协作模式与防死循环升级
- **小队（`squads`）**：由一名队长（Lead）和若干队员智能体组成，每位成员配有明确职责说明，支持 **4 种编排模式**：
  1. **队长派单模式（`leader_dispatch`）**：任务指派给小队时先由队长接手拆解，队长在评论中通过 `@` 委派队员执行，队员完成后回报队长汇总。
  2. **成员直接交接模式（`direct_handoff`）**：队员之间可根据职责直接在评论中 `@` 下一位队员接力处理。当同一对成员连续来回满 **3 轮**或同一任务在 **24 小时内**累计小队内部交接满 **20 次**时，系统强制截断平级交接并自动升级转交队长裁决。
  3. **并行评审扇出与汇总模式（`parallel_review`）**：任务交由小队时，系统在同一事务内按智能体 UUID 升序加锁并并发向全体非队长队员派发 `squad_parallel` 运行；当最后一个并行队员运行结束时，系统自动入队一次队长的 `squad_synthesis` 汇总运行，收敛多视角审查或实现方案。
  4. **主创-复核内循环模式（`maker_checker`）**：任务先派发给队员担任主创（Maker，`squad_dispatch`），完成后自动流转给队长担任复核人（Checker，`squad_review`）；队长复核不通过则退回主创继续修改，复核通过后再完成小队对外交付。
- **归档平滑移交**：归档小队时，其名下任务与工作流步骤在同一事务内平滑转交给仍活跃的原队长，且该管理性移交本身不会误触发新运行。

### 3.7 技能库四类来源与 MCP 优先级合并
- **技能库（`skills`）**：支持网页手动编写 `SKILL.md`、本地上传文件/目录/ZIP（含 `baton skill import`）、从 GitHub 仓库拉取导入、从在线执行端扫描发现复制四种渠道；同名冲突支持 `abort`、`overwrite`、`rename`、`skip`。
- **MCP 服务三级优先级合并（`mcp_servers`）**：支持配置工作区级共享 MCP 服务与智能体级私有 MCP 服务。执行端准备运行时在本地与宿主机 CLI 配置合并，同名服务的覆盖优先级严格为：
  **智能体私有配置 > 工作区共享配置 > 执行端本机 CLI 配置**。

### 3.8 私密对话、快捷对话抽屉、用量治理与单文件回放导出
- **私密对话（`chats`）与全局快捷对话抽屉（`⌘J` / `Ctrl+J`）**：成员与单个智能体的私享会话空间，工作区内其他成员与管理员均不可见；支持流式回复、中途追加、一键「建为任务」以及任意页面唤起并附带当前任务上下文的非模态快捷抽屉。
- **用量分账、工作区软预算、上下文回执与单文件回放导出**：
  - 公开任务运行用量与个人私密对话用量严格隔离；工作区 7 天 / 30 天软预算（80% 预警、100% 超额提示）与智能体单次运行硬预算互补配合。
  - 每次运行记录双阶段脱敏「收到的上下文」回执（仅保存键名与计数，绝不回显密钥原文或运行令牌），并支持一键导出自包含、已脱敏的**单文件交互式 HTML 运行回放包**或 **Mermaid 时序流程图**。

---

## 4. 执行端协议、三级目录隔离与 Baton Ship 交付闭环

### 4.1 出站 WebSocket 提醒与轮询兜底认领
```mermaid
sequenceDiagram
  participant S as Baton Server
  participant D as baton daemon
  participant C as 编码 CLI 子进程 (宿主机或容器沙箱)
  participant G as GitHub / GitLab API

  D->>S: 建立出站连接 /api/daemon/ws (注册运行时代次与并发度)
  S-->>D: 推送新待办提醒 (wake signal)
  Note over D,S: 提醒丢失或重连期间由定时 HTTP 轮询兜底
  D->>S: POST /api/daemon/runs/claim (按可用槽位拉取执行包)
  S-->>D: 返回执行包 (任务上下文 + 护栏阈值 + 技能包 + 一次性 BATON_RUN_TOKEN)
  D->>D: 准备隔离目录 (in_place / worktree / docker_worktree) · 注入技能与 MCP
  D->>C: 启动 CLI 子进程 (仅通过环境变量注入 BATON_RUN_TOKEN)
  C->>S: 使用 baton CLI 读写关联任务 / 发表署名评论 / 推进状态
  C-->>D: 输出流式事件与 Token 用量 (BudgetTracker & DoomLoopDetector 实时守卫)
  D->>D: 提交 baton/<issue> 分支 · 执行 Baton Ship Diff 密钥扫描
  opt 开启 auto_pr 且密钥扫描通过
    D->>G: 推送分支并创建/复用 Draft PR
    G-->>D: 返回 Draft PR URL
  end
  D->>S: 上报规范化 RunEvent、上下文回执、PR URL 与最终结果
```

- **拉模式认领与故障自愈**：`/api/daemon/ws` 仅承担低延迟唤醒、取消指令、目录浏览与供应商状态 RPC；认领始终由执行端按剩余槽位主动拉取并配合定时轮询兜底。运行心跳超时由 `RunSweeper` 回收，临时性执行故障自动重试一次，重试仍失败时将尚在「进行中」的任务安全退回「待处理」。

### 4.2 运行级一次性令牌（`BATON_RUN_TOKEN`）
- 每次认领成功时，服务端签发仅绑定该 `run_id` 与该 `agent_id` 的短期令牌（认领响应上限 64 MiB，超限自动撤销令牌并退回队列）。
- CLI 检测到环境变量中的 `BATON_RUN_TOKEN` 时完全忽略宿主机个人登录凭据，服务端强制按令牌锁定操作者身份，并在运行结束或取消时立即吊销；运行结束时执行端仅清理本次运行自身挂载的临时文件，绝不误删仓库原有同名文件。

### 4.3 三级本地目录隔离：`in_place`、`worktree` 与 `docker_worktree`
项目绑定执行端本地目录后，支持按资源粒度随时切换三种工作目录隔离策略：

| 维度 | 原地修改（`in_place`） | 并行隔离（`worktree`） | 容器沙箱隔离（`docker_worktree`） |
| --- | --- | --- | --- |
| **适用条件** | 任意本地目录（含非 Git 目录或空仓库） | 至少包含一次提交的 Git 仓库 | 至少包含一次提交的 Git 仓库且宿主机安装 Docker |
| **并发行为** | 同一目录串行排队，展示占用中的公开任务编号 | 多智能体/多任务在独立 Git Worktree 中并行执行 | 多智能体/多任务在各自独立 Worktree + 独立容器中并行执行 |
| **系统隔离边界** | 宿主机守护进程用户权限 | 宿主机守护进程用户权限 + Git 工作树文件隔离 | 一次性非特权 Docker 容器文件系统与进程边界隔离 |
| **成果交付与残留保护** | 直接留在原目录工作区 | 同一任务的可写运行排队并回放未提交改动，完成后提交至 `baton/<issue>`，残留脏文件另存至隐藏 Git 引用 | 与 `worktree` 相同：容器退出销毁后由宿主机守护进程完成分支提交与残留保护 |

### 4.4 Baton Ship 自动 Draft PR 与 CI 自动修复闭环
同一任务的所有智能体共用小写任务编号命名的分支。并行评审使用分离检出的只读快照。连接未声明分支模型的旧服务端时，执行端沿用 `baton/<agent>/<issue>`。

同项目子任务首次创建分支时继承本机已验证归属的父分支，沿用父分支里的本地改动，由父任务统一交付 PR。运行包给出已完成的子任务与前置任务。执行端等待来源运行收尾，固定来源提交后依次合并，小队任务由队长合入子任务。Diff 起点取自动合并前的提交。遇到首个冲突就交给当次智能体解决，容器中由智能体改文件、执行端暂存并完成合并。缺失、超时或仍待合入的来源编号记入该次运行关联的任务动态。

1. **高置信度 Diff 密钥泄漏扫描（`daemon/ship.go`）**：在开启 `auto_pr` 的 `worktree` / `docker_worktree` 运行成功后，执行端在推送前逐个扫描任务分支待推送提交的新增行，检查敏感凭据（`sk-*`、`ghp_*` / `github_pat_*`、`AKIA*`、`xox*`、PEM 私钥、`bat_*` 等，包含通过合并进入任务分支的提交）。一旦发现泄漏，立即阻断推送并以 `ship_secret_detected` 失败退出，仅记录规则类型与文件路径，绝不回传密钥原文。
2. **GitHub / GitLab Draft PR 创建**：扫描通过后推送分支，使用执行端或智能体配置的 `GITHUB_TOKEN` / `GH_TOKEN` / `GITLAB_TOKEN` 创建或复用已有 Draft PR / MR，并将 `pr_url` 持久化到运行与任务动态中。
3. **最多 3 轮 CI 自动修复（`service/issue_ci.go`）**：外部 CI 或命令行通过 `POST /api/issues/{issue}/ci-status`（`baton issue ci-report`）上报 `passed` 或 `failed`。上报 `failed` 时系统写入格式化日志评论并自动入队 `ci_fix` 运行；同一任务累计达到 **3 次** `ci_fix` 后自动停止重派（`limit_reached=true`），防止无限消耗算力。

### 4.5 引擎能力矩阵与运行中实时引导（Mid-Run Steering）
- **Pi（RPC 流式双向交互）**：通过持久 RPC 通道实时注入新评论或死循环纠偏提示，确认接收后标记为「已送达当前运行」。
- **Claude Code（流式标准输入注入）**：写入流式输入队列并等待最多 2 分钟回显确认；超时未被纳入则主动撤回并标为「未能送达」（可一键「作为新运行发送」），断线重连不重复消费。
- **Codex、Grok 与 PraisonAI（单轮执行 + 会话续接）**：单次进程读取初始提示词执行，忙碌期间新 `@` 评论引导排入下一轮运行并通过持久化会话上下文衔接。

---

## 5. 多平台分发、一键生产部署与自动更新机制

### 5.1 六大系统与架构交叉编译与服务端托管
Baton 通过纯 Go 静态编译构建无外部依赖的单文件 CLI 与执行端，原生支持 `darwin/arm64`、`darwin/amd64`、`linux/amd64`、`linux/arm64`、`windows/amd64`、`windows/arm64` 六大目标。服务端内置 `/api/cli/version`、`/api/cli/binary`（带 `X-Baton-SHA256` 响应头）、POSIX `/api/cli/install.sh` 与 PowerShell `/api/cli/install.ps1` 一键安装端点。

### 5.2 CLI 双源原子更新与执行端在途排空平滑自更新
- `baton update` 支持 `auto` / `server` / `github` 更新源，经 SHA-256 强校验后在 Unix 原子 `rename`、在 Windows 重命名 `.old` 后无损替换。
- `baton daemon` 默认启用后台更新检查：新二进制校验落盘后立即停止认领新运行，待本机所有在途运行自然归零后通过 `daemon.ErrRestartForUpdate` 平滑重启（Unix 原地 `exec` 保持 PID 不变，Windows 拉起新版后台进程）。
- 自托管源码部署可通过 `make update` 一键完成代码拉取、数据库迁移、构建与服务重启；桌面客户端（`apps/desktop`）内置 `electron-updater` 应用内检查下载与一键重启更新。

### 5.3 一键生产 Docker 编排栈（`Dockerfile` + `deploy/`）
仓库根目录提供多阶段可复现 `Dockerfile`（`server` 目标预置非特权 `baton` 用户与全部 6 平台 CLI 分发二进制，`web` 目标运行生产态 Next.js 服务），搭配 `deploy/docker-compose.prod.yml` 与 `deploy/Caddyfile` 实现单命令生产拉起：
- `postgres`（`postgres:17-alpine` 持久化数据卷与健康检查）→ `migrate`（`baton-migrate up` 一次性迁移守卫）→ `server`（挂载 `baton_uploads` 附件卷并加载 `deploy/.env.prod` 邮件/SSO/密钥配置）→ `web` → `caddy`（自动签发与续期 Let's Encrypt HTTPS 证书，或在内网直接提供 HTTP 服务，并将 `/api/*` 与 `/health` 含双通道 WebSocket 直通转发至 `server:8080`）。

---

## 6. 架构铁律与明确不做的事

随着容器沙箱隔离（`docker_worktree`）、SMTP / Resend 邮件网关、GitHub OAuth / 通用 OIDC 单点登录、服务端可撤销设备会话（`user_sessions`）及一键 Docker 生产部署栈的落地，Baton 已完整具备团队生产环境自托管能力。为保持架构长期低熵与安全边界诚实，以下核心不变量始终严格坚守，明确列为「绝不做」的红线：

1. **绝不托管大模型密钥与推理网关**：服务端不保存用户的 LLM 供应商 API Key 或 OAuth 订阅令牌，也不代理转发任何大模型推理流量；推理凭据与本地模型始终留在执行端机器上。
2. **绝不做应用层伪命令黑名单沙箱**：不在进程内用正则表达式或命令黑名单伪装安全隔离；强隔离统一依靠操作系统账户边界、`docker_worktree` 容器沙箱或独立虚拟机提供。
3. **绝不允许执行端直连数据库**：无论单机开发还是多机生产部署，`baton daemon` 只通过受控的 HTTP / WebSocket 协议与服务端通信，绝不共享数据库连接或凭据。
4. **绝不在数据库层使用 SQL 外键或级联触发器**：跨表引用完整性与级联清理统一由 `service` 层在严格单调锁序事务中显式维护，并由数据库目录检查与运行时锁序追踪器持续强制校验。
5. **绝不弱化或移除 `workspace_id` 多工作区隔离边界**：即便在单团队自托管部署下，所有业务表、SQL 查询、实时广播通道与前端查询缓存键均必须完整保留 `workspace_id` 租户隔离维度。

### 智能体交付与验收

智能体把任务移入未配置处理者的 `in_review` 时，服务端优先请任务责任人验收，其次请仍在工作区的人类创建者验收。运行包给出交付状态。父任务由智能体或小队执行的子任务由父任务负责方收口。成员通过接力官建任务时，默认由该成员承担责任。退回原因和行内意见随下一次运行交付，包括没有项目的任务。

本机任务分支的累计 Diff 按交付运行保存。通过后，纯本机任务进入下一步，验收人在目标分支上自行执行面板提供的合并命令。自动 PR 任务通过后仍在审核中，全部关联 PR 合并后完成。验收轮次以工作区已有的 Webhook 密钥验证平台合并事件。执行端离线或确认失败时可以重试，或仅记录通过并自行处理草稿。

删除含有任务或文档的私有项目时，服务端先返回两类内容的数量。删除者确认这些内容将对整个工作区可见后，服务端才解除关联并删除项目。

### 工作区文档协作

文档附件按当前读者可见的文档（含历史修订）授权。同一附件也可通过读者能查看的关联任务或交付版本下载。

对话、任务和讨论用 `[doc](mention://doc/<uuid>)` 保存文档引用。客户端以当前读者身份解析标题；不可访问的引用显示「无权查看的文档」。文档活动按当前项目可见性发送，权限变化触发不含文档 ID 的刷新。验收历史按当前读者过滤文档交付快照。运行按发起成员的权限读取提及文档的当前标题、版本与 Markdown。私有项目文档按触发成员的项目身份授权。智能体可归档文档，删除由成员操作。

编辑页和 `baton doc update` 以打开时的版本为基准，按 Markdown 顶层块合并。修改同一块发生冲突时保留草稿。智能体通过 `baton doc edit <id> --old <quote> --new <text>` 替换引用，或用 `--replace-all` 替换全部匹配。历史保留版本号、完整正文、运行来源和逐块作者。连续的无摘要成员保存按从第一条起的 30 分钟窗口展示，超过 24 小时的中间版本可清理，交付物引用的版本始终保留。

讨论回复平铺在根评论下。成员提及优先于参与者通知。成员召唤智能体后，每个讨论与智能体共用一个只读载体对话，追问逐轮排队，最终回复回到讨论中。解决和重新打开作用于根评论，删除根评论会删除整串。

网页和桌面端打开文档即可修改标题与正文。单人编辑时停笔 1.5 秒后自动保存。启用协同服务时，首次同步完成后显示「实时协作」与在线头像，正文显示其他编辑者的光标和选区，正文由协同服务保存。标题仍通过文档接口保存。输入法组词期间延后应用远端正文修改。断线时可继续输入，短暂中断后自动补齐；持续断开时恢复单人自动保存，并在服务恢复后重新加入。选中正文可发起讨论，右侧显示讨论或历史。宽窗口中，正文达到三个标题时显示大纲。多位作者的文档按连续顶层块在左侧显示作者头像与色条，成员可在更多操作中关闭。

`@baton/editor` 在浏览器和 Node 共用 Tiptap 结构与 Markdown 转换。每个顶层 Markdown 块对应一个编辑器顶层节点，列表、表格和引用的子节点属于整块。纯空文档使用空段落作为输入位置。未支持的 Markdown 用保存原文的节点表示。作者数组长度与源块数不符时隐藏标记，避免把未知段落归给错误的人。历史版本里的附件引用参与上传清理检查，使旧版本仍能显示图片。
