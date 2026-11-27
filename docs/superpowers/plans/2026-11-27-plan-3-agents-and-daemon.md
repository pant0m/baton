# 计划三：智能体、技能、MCP、执行端（Daemon）、Pi 适配器与运行日志 Implementation Plan (v2, Astra-reviewed)

> **For agentic workers:** Use subagent-driven development with strict lane ownership (`server` / `protocol` / `agent` / `daemon` / `web`) and independent cross-review per task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在计划二的任务看板之上打通「服务端 ↔ 执行端（`baton daemon`）↔ Pi 1.6.1 CLI」完整闭环：管理智能体（含归档/恢复、一句话生成）、技能（手动/本地/GitHub/从执行端复制四种来源）、MCP 配置（工作区共享 + 智能体私有 + 本机合并）、运行时与在线目录选择、任务指派触发运行、运行队列与并发/重试控制、一次性运行令牌与 Pi 扩展工具、实时执行日志。

**Architecture:** 延续 `router → middleware → handler → service → sqlc → PostgreSQL` 分层。新增 `server/pkg/protocol`（服务端与执行端共享 DTO 与 WS 信封，零外部依赖）、`server/internal/daemonws`（执行端独立 WebSocket 通道与带代次/连接隔离的受控 RPC）、`server/pkg/agent` + `server/pkg/agent/pi`（统一 CLI 适配器 + Pi 1.6.1 `--mode json` 实现与嵌入式扩展）、`server/internal/daemon`（执行端守护进程，只经由 `pkg/protocol` 与 HTTP 访问服务端，严禁直连数据库）。前端继续沿用 `views → core + ui`，TanStack Query 管数据、Zustand 管界面状态、WebSocket 只做实时通知与缓存校准。

**Tech Stack:** 沿用计划一/二（Go 1.27、Chi、pgx、sqlc、gorilla/websocket、cobra、Next.js 16、React 19、TanStack Query 5、Zustand 5、zod 4、Vitest 4、Playwright），新增 Pi 1.6.1 适配器（`--mode json`，预留 `--mode rpc` 给计划四）。默认测试绝不调用本机真实 `pi` 或访问外网；全部采用测试自建假可执行文件与 mock HTTP 客户端。

**Spec:** `docs/superpowers/specs/2026-11-26-agent-collab-platform-design.md` 第 2、3、4.1、4.2（本地目录选择）、4.4、4.8、5.1–5.5、6 节；`AGENTS.md`；行为摘要 `.superpowers/sdd/plan-3-reference-digest.md`；架构评审 `.superpowers/sdd/2026-11-27-plan-3-agents-and-daemon/plan-3-review-astra.md`（B1–B9、I1–I5 全部合入本定稿）。

---

## 范围划分

| 做（计划三） | 留给计划四（多智能体协作） | 第一版不做 |
|---|---|---|
| 智能体 CRUD、归档/恢复、一句话生成草案 | 小队（squad）、队长与成员协作模式 | 多 CLI（Claude Code/Codex/Grok 等） |
| 技能库（4 种来源 + 冲突策略 + 大小限制 + 绑定/停用） | 评论 `@` 路由触发智能体 | 用量分析大盘、订阅额度展示 |
| MCP（工作区共享库 + 智能体私有 + 执行端 3 层权威合并） | 工作流交接给智能体/小队自动触发运行 | 执行端开机自启 / 自动更新 |
| 运行时注册（带代次防乱序）、`baton daemon start`、心跳/轮询、重启回收 | 直接聊天（不建任务对话） | 平台沙箱 / 权限档位 |
| 在线执行端本地目录浏览（限定根目录）与项目绑定 | 运行中实时插话（`pi --mode rpc`） | 多实例服务端间事件转发 |
| 成员指派任务给智能体入队、并发上限、重试上限 2 次、失败退回 `todo` | 智能体指派/触发其他智能体的有界委派 | |
| 一次性运行令牌（`bat_run_`）+ 字段级权限白名单 + Pi 扩展工具 | | |
| 顺序幂等执行日志、工具调用、单调覆盖用量、时间线串联、手动取消 | | |

> 注：计划三正式放开**任务负责人（`assignee`）**与**工作流步骤交接人（`handler`）**的 `agent` 类型（工作流步骤可保存 `agent` 交接人，但自动交接仍保持成员交接；`project.lead` 在计划三仍保持仅限 `member`，`squad` 一律 `400 not_supported_yet`）。计划三中仅**成员操作**把非 `backlog` 任务指派给活跃智能体或将已指派给活跃智能体的任务移出 `backlog` 时入队运行；运行令牌发起的创建/移动不自动入队（杜绝智能体自触发死循环）。

---

## Global Constraints & Architectural Rulings（含 B1–B9、I1–I5 定案）

1. **继承约束**：计划一、二全部 Global Constraints 生效（不复制参考项目代码/SQL/提示词/文案；不建外键；所有业务表带 `workspace_id` 且查询过滤；`generated/` 不手改；迁移只增不改，从 `017` 起；英文标识符与提交信息，中文文案集中于 `packages/views/i18n/zh.ts`；包边界；zod 校验；不推送）。
2. **执行端隔离**：`server/internal/daemon`、`server/pkg/agent`、`server/pkg/protocol` 不得导入 `server/pkg/db` 或访问数据库；服务端代码（`handler`/`service`/`daemonws`）中不得出现具体 CLI 名称或参数（只在 `pkg/agent` 与 `internal/daemon` 出现）。
3. **全局锁顺序与精确挂点（B3 + B4，Task 1 写入 `AGENTS.md`）**：
   - 统一行锁序：`(1) workspaces` → `(2) issue_statuses (key asc)` → `(3) workflows` → `(4) projects` → `(5) issues (id asc)` → `(6) comments (root, replies id asc)` → `(7) attachments (id asc)` → `(8) runtimes (id asc)` → `(9) agents (id asc)` → `(10a) skills (id asc)` → `(10b) mcp_servers (id asc)` → `(11) runs (id asc)`。
   - **删除任务钩子显式分阶段**：`handler.New` 与 `NewIssueService` 必须按 `comments(6) → attachments(7) → runs(11) → pins` 显式顺序执行，绝不可把 `runs` 放在 `attachments` 之前；事务内收集待取消 run ID，提交后通知 `daemonws`。
   - **工作流/任务校验智能体延迟加锁**：`WorkflowService.Update`、`IssueService.Create/Update/Move` 在完成全部前序锁（含 `bindAttachments(7)`）后再按 `id asc` 对变更涉及的 `agents(9)` 加 `FOR SHARE` 锁。
   - **认领与执行包装配两阶段（B3）**：
     - 阶段 1（认领事务）：先无锁选出候选用例 ID，再严格按 `runtimes(8, FOR UPDATE) → agents(9, FOR UPDATE) → runs(11, FOR UPDATE SKIP LOCKED)` 加锁复核工作区、当前 `generation`、运行时绑定（队列运行跟随智能体当前 `runtime_id`）、未归档、剩余并发槽位 `min(daemon_free, agent_free)`、同 `(workspace_id, agent_id, issue_id)` 无其他活跃运行（数据库部分唯一索引兜底）、`status='queued'`；置为 `claimed`，同事务签发 `run_token` 并提交。
     - 阶段 2（执行包装配）：单独一个 `READ ONLY` + `REPEATABLE READ` 事务（不加行锁，同一 MVCC 快照）读取任务、项目、项目资源、智能体配置、启用技能与文件、启用工作区 MCP 与智能体私有 MCP、历史 `session_id`，响应带 `Cache-Control: no-store`。
   - **终结、重试与失败退回 `todo`（B4）**：无锁预读不可变 ID，再于单一事务内按 `workspaces(1) → issue_statuses(2, 'todo') → issues(5) → runtimes(8, FOR SHARE) → agents(9, FOR SHARE) → runs(11, FOR UPDATE)` 原子完成：终态写入、吊销 `run_token`、若 `transient && attempt < 2` 插入 `attempt=2`（`retry_of_run_id` 部分唯一索引防双重试）、若无重试且任务无其他 `queued`/`claimed`/`running` 运行且状态为 `in_progress` 则移至 `todo` 列顶并记 `status_changed (reason="run_failed")` 活动（不触发自动交接/入队）。
   - **运行令牌写操作即时吊销（B2）**：所有 `bat_run_` 写事务在锁定 `issues(5)` / `comments(6)` 之后、提交之前，对源 `runs(11)` 加 `FOR SHARE` 锁复核 `status IN ('claimed','running')` 且令牌未过期未吊销。
4. **执行端代次、归属、心跳与取消围栏（B5）**：
   - `runtimes` 表保存 `owner_user_id`、`daemon_secret_hash`（首次注册或持久化机器凭据，绝不返回浏览器）和单调递增 `generation bigint`。
   - `POST /api/daemon/register` 在 `runtimes(8, FOR UPDATE)` 下执行：同 `boot_id` 重复注册幂等返回当前 `generation`；新 `boot_id` 仅在满足期望 `generation`（CAS）时递增 `generation` 并先提交（立刻封死旧代次），随后逐条按 B4 锁序回收 `generation < current_generation` 的旧 `claimed`/`running` 运行（服务端崩溃间隙由 `RunSweeper` 补扫）。
   - 所有执行端 HTTP/WS 接口与 RPC 均校验 `(workspace_id, owner_user_id, runtime_id, generation)`；`daemonws.Hub` 按精确 `conn_id` 登记与注销，旧连接断开绝不注销新连接。
   - 统一在线口径（列表 / Hub / 清扫器三处一致）：`now - last_heartbeat_at <= 60s`。执行端每 15s 发 WS 心跳且对活跃运行每 15s 发 HTTP 运行心跳（含等待目录锁期间）；HTTP 运行心跳返回 `{ status, cancel_requested }`，断网/WS 异常时也能在 15s 内发现取消并终止等待或进程组。
   - `POST /api/daemon/runs/{id}/start` 必须收到服务端确认后才允许启动 Pi；若已被取消/回收/代次过期则放弃启动。
5. **运行令牌（`bat_run_`）字段级白名单与身份解耦（B1 + B2）**：
   - `middleware/auth.go` 拆分为 `UserPrincipal` 与 `RunPrincipal{RunID, AgentID, IssueID, WorkspaceID}`；`RequireUser` 拒绝 `bat_run_`（`403`）；`RequireActor` 仅挂在精确枚举的白名单路由；无效 Bearer 绝不回退 Cookie；冲突 `X-Workspace-ID` 返回 `403`，重复头返回 `400`；过期/终态/已撤销返回 `401`。
   - 允许读：`GET` 工作区上下文（issues/children/comments/activities/attachments 元数据、statuses、workflows、projects、members 无邮箱、agents 仅展示字段无 env/args）。`/api/attachments/{id}` 原始字节下载在计划三保持仅限成员。
   - 允许写（**移除通用 `PATCH /api/issues/{issue}` 授权！**）：
     - `POST /api/issues`：仅允许 `title`、`description`、`priority`、`status_key`、可选 `parent_id`（若传必须等于 `principal.IssueID` 并继承父任务项目）；拒绝 `assignee`、`position`、`description_attachment_ids`、身份字段；禁止自动入队。
     - `POST /api/issues/{issue}/move`：仅限 `principal.IssueID`（同工作区其他任务返回 `403`），仅允许 `status_key`（拒绝锚点字段，拒绝直接移入 `done` 分类——设计文档 §4.3 规定“已完成”留给人或代码合并触发），同状态为幂等 no-op，禁止自动入队。
     - `POST /api/issues/{issue}/comments`：仅限 `principal.IssueID`，仅允许 `body` + 同任务 `reply_to_id`，服务端强制 `author = {type: "agent", id: principal.AgentID}`，拒绝 `attachment_ids`。
   - `baton` CLI 在检测到 `BATON_RUN_TOKEN` 时强制从环境变量解析 `(BATON_API_URL, BATON_WORKSPACE_ID, BATON_RUN_TOKEN)` 且不读取 `~/.baton/config.json`（缺失/失效直接失败关闭），且 `baton issue status` 走 `POST /api/issues/{issue}/move`（成员模式行为不变）。
6. **Pi 1.6.1 权威 MCP 优先级、会话与扩展（B6 + I1 + I2）**：
   - **MCP 优先级**：`RunExecutionBundle` 分别下发 `workspace_mcp_servers` 与 `agent_private_mcp_servers`。执行端本地读取 `~/.pi/agent/mcp.json` 与仓库 `.pi/mcp.json`（按 Pi 项目覆盖用户语义合并，保留本机 OAuth/exposure 字段），再依次叠加启用的工作区 MCP 与智能体私有 MCP（按 `-`/`_` 归一化名整条替换）。写入本次运行独享临时 `PI_CODING_AGENT_DIR`（`0700/0600`，仅拷贝/只读链接必要的 auth/models 文件，不把被覆盖的受管服务器混用他处 OAuth 凭据）。
   - **启动参数**：以 **`--no-approve`** 启动 Pi 1.6.1，阻止 Pi 二次读取仓库 `.pi/mcp.json` 或未受控扩展覆盖执行端合并结果；通过 `--extension builtin:mcp`（及所需内置扩展）+ `-e <tempDir>/baton-tools.ts` 加载扩展，并通过可重复 `--skill <path>` 显式传入仓库原有技能目录与执行端注入技能目录。
   - **技能与碰撞**：验证或补全合法 `SKILL.md` frontmatter（含唯一 `name` 与 `description`，保证 Pi 1.6.1 正常加载），注入 `<workDir>/.pi/skills/<unique-dir>/` 前在 `<daemonDataDir>/manifests/<run-id>.json` 先落盘清册，使用 `os.OpenRoot` + `O_CREATE|O_EXCL` 不跟随符号链接；退出/失败/重启时仅清理自建文件，绝不破坏仓库已有文件。
   - **会话续接**：Pi 1.6.1 `--session-id <uuid>` + `--session-dir <daemonPrivateDir>` 自动打开或创建对应当前规范目录的会话；跨运行时/换目录/文件缺失时开启新会话并保留工作树文件。
   - **嵌入式 `baton-tools.ts`**：经 `-e` 加载，直接引用 Pi 宿主提供的 `@earendil-works/pi-coding-agent`（type-only）与 `typebox`，注册 `baton_issue_get`、`baton_issue_list`、`baton_issue_create`、`baton_issue_status`、`baton_issue_comment`，无 UI 调用、无 stdout 杂音。
   - **任务输入**：受信任智能体 `instructions` 放 `--append-system-prompt`，任务正文作为有界 **stdin** 传给 `pi --mode json --print`；`custom_args` 仅放行适配器白名单参数并禁止位置参数/文件引用/模式/扩展/工具/会话参数。
7. **密钥卫生与脱敏（B7）**：
   - 浏览器与实时事件一律走专用公开投影（绝不序列化 DB 行或执行包）；`agents.env_vars` 仅返回键名列表（PATCH 支持设值与 `null` 清除）；文档明示“单机/自托管信任数据库静态存储”前提。
   - 子进程环境显式白名单构造（剥离 daemon PAT/secret，禁止 agent 覆盖 `BATON_*`/`PI_*`/`LD_*`/`DYLD_*`，最后写入受信任控制变量）。
   - 流式脱敏器（带尾部滑动窗口防跨 chunk 拆分泄露）在持久化与发送 `run_events`/错误/stderr 前替换全部已知密钥与 `bat_`/`bat_run_` 模式；同时如实说明无沙箱模式下子进程自身本地会话文件属执行端本机信任范围。
8. **导入与 Daemon RPC 安全边界（B8 + B9 + I3）**：
   - **GitHub 导入**：严格解析 `https://github.com/<owner>/<repo>(/tree/<ref>(/<path>)?)?`（无凭据、无自定义端口），固定请求 `https://api.github.com` 解析单一 commit SHA，禁用任意跳重定向，拒绝符号链接/子模块/截断树，流式限额（`SKILL.md` ≤ 1 MiB，单文件 ≤ 1 MiB，最多 512 附带文件合计 ≤ 8 MiB）。ZIP/多文件上传限压缩体 ≤ 16 MiB 并流式验解压字节、条目数、路径规范、防 ZIP slip 与别名覆盖，整批校验通过后原子替换。
   - **HTTP 请求体限额**：保留普通 JSON 路由 64 KiB 限额，为技能导入（≤ 16 MiB）和执行日志批量上报（≤ 1 MiB）使用显式路由级上限。
   - **目录浏览与技能扫描 RPC**：执行端配置允许浏览根目录（默认 `$HOME`），使用 `os.OpenRoot` 校验规范路径防符号链接逃逸，运行准备阶段同样复检根目录包含性；技能扫描仅限 `~/.pi/agent/skills` 与 `~/.agents/skills`，返回绑定 `(runtime_id, generation, root, rel_path)` 的不透明 `candidate_id`（不接受调用方任意路径）；`import/runtime` 与 `agents/generate` 限 `owner`/`admin`。
   - **AI 一句话生成**：在空临时目录以 `--no-session --no-tools --no-mcp --no-extensions --no-skills --no-context-files --no-approve` 执行，解析最终助手文本中的有界 JSON，服务端校验长度与 `suggested_skill_ids` 归属。
   - **真实资源类型与锁（B9）**：对齐计划二真实存储 `kind = "repository"`（`ref.url` + 可选 `ref.git_ref`，多个时按 `position ASC, id ASC` 选第一条）与 `kind = "local_directory"`（`ref.machine_id`, `ref.path`, `ref.mode`）。若项目仅配置了其他机器的 `local_directory`，报明确永久准备失败 `machine_mismatch`，不静默退回 scratch。单进程 `daemon.lock`（flock）+ 覆盖 `in_place`/worktree/scratch 三类的规范路径写锁 + 仓库缓存/worktree 串行锁。
   - **顺序日志与用量（I3）**：单运行单发送协程按递增 `seq` 批量上报并在收到确认后推进；浏览器统一消费 `run:changed` 与 `run_event:created`，`after_seq` 按连续序号翻页追平；用量按 `turn`/单调计数覆盖不回退。

---

## Review Focus（必测红线）

1. **归档与认领竞态**：双事务屏障强迫交错“归档智能体”与“认领运行”，归档后绝不出现新 `claimed`/`running`。→ T4
2. **并发认领、重试幂等与退回竞态**：双事务屏障测试并发认领、重复失败上报（`retry_of_run_id` 唯一约束）、终结退回 `todo` vs 并发重指派/移动。→ T4
3. **运行令牌权限与即时吊销**：完整 HTTP 矩阵（字段级校验、同工作区错任务 `403`、禁 `PATCH`/删附件/移入 `done`/递归入队、写事务内并发取消即时生效 `401`、CLI 失败关闭）。→ T5
4. **执行端代次与断网取消**：乱序旧注册被拒绝、旧 WS 断开不挤掉新连接、断 WS 期间经 15s HTTP 心跳取消目录等待与运行中子进程。→ T6、T9
5. **Pi MCP 权威合并与仓库保护**：4 种赢家对照（含仓库 `.pi/mcp.json` 同名碰撞与只写 `enabled:false` 覆盖）、`--no-approve` 生效、仓库技能不被覆盖、跨 chunk 密钥脱敏。→ T8、T9
6. **零真实 CLI / 零外网默认测试**：`make test` / `make check` 绝不调用本机真实 `pi` 或外网；真实 Pi 冒烟由 `//go:build real_agent_smoke` + `BATON_RUN_REAL_AGENT_SMOKE=1` 隔离。→ T2、T8、T9、T15

---

## 任务拆解与并行轨道

- **Wave 1（立即并发）**：**T7**（`server/pkg/protocol`，纯协议无依赖，最先落地） + **T1**（Server：运行时与智能体 + 锁序文档 + 解锁 `agent`）
- **Wave 2（并发）**：**T2**（Server：技能库与导入） + **T8**（Agent：`server/pkg/agent` + Pi 1.6.1 适配器，依赖 T7）
- **Wave 3**：**T3**（Server：MCP 配置）→ **T4**（Server：运行队列、认领、令牌签发/吊销、重试与退回；分两笔提交便于审阅）
- **Wave 4（并发）**：**T5**（Server：运行令牌中间件/白名单/日志用量上报）→ **T6**（Server：`daemonws` + 代次回收 + 清扫器 + 受控 RPC + 浏览器实时事件）；T6 契约冻结合入后立即并发启动 **T9**（Daemon + CLI）与 **T10–T14**（Web 轨道串行）！
- **Wave 5**：**T15**（全栈 E2E：假 Pi + 真 Daemon + 真服务端 + 真浏览器 + 文档）→ 全分支交叉终审 → `make check`。

---

### Task 1 (Server): 运行时与智能体管理 + 解锁 `agent` 负责人/工作流交接人

**Files:**
- Modify: `AGENTS.md`（更新“锁的顺序”第 8–11 类及显式删任务钩子序）
- Create: `server/migrations/017_runtimes.{up,down}.sql`、`018_agents.{up,down}.sql`
- Create: `server/pkg/db/queries/runtimes.sql`、`agents.sql`
- Create: `server/internal/service/runtime.go`、`runtime_test.go`、`agent.go`、`agent_test.go`
- Create: `server/internal/handler/runtimes.go`、`agents.go`、`agents_test.go`
- Modify: `server/internal/service/issue.go`、`issue_handoff.go`、`workflow.go`、`workflow_rules.go`、`project.go`、`events.go`
- Modify: `server/internal/handler/handler.go`

**Contracts:**
- `runtimes`：`id`, `workspace_id`, `owner_user_id`, `machine_id`, `machine_name`, `cli_kind`, `cli_version`, `max_concurrency`（默认 20，1..100）, `daemon_secret_hash`, `boot_id`, `generation bigint not null default 1`, `last_heartbeat_at`, `created_at`, `updated_at`；唯一 `(workspace_id, machine_id, cli_kind)`。在线态统一由 `now - last_heartbeat_at <= 60s` 计算。
- `agents`：`id`, `workspace_id`, `runtime_id`, `name`, `description`, `instructions`, `model`, `thinking_level`, `env_vars jsonb`（公开投影只返 `env_var_keys: string[]`，PATCH 支持设值与 `null` 删除键）, `custom_args jsonb`（字符串数组，上限 32 条、每条 ≤ 256 字节，通用校验不嵌入具体 CLI 标志）, `max_concurrency int`（默认 6，1..50）, `archived_at timestamptz`, `created_by uuid`, `created_at`, `updated_at`；未归档 `(workspace_id, lower(name))` 唯一。
- HTTP 接口：
  - `GET /api/runtimes`（成员可读，含计算的 `online: bool`，**不含 `daemon_secret_hash`**）
  - `POST /api/daemon/register`（PAT 认证，携带 `machine_id`、`machine_name`、`boot_id`、`daemon_secret`、`expected_generation`、`runtimes: [{cli_kind, cli_version, max_concurrency}]`；校验机器归属与 `daemon_secret_hash`，同 `boot_id` 幂等，新 `boot_id` CAS 递增 `generation`；预留 `OnRuntimeGenerationReplaced` 后置回调给 T6）
  - `GET /api/agents?include_archived=false`、`POST /api/agents`、`GET /api/agents/{id}`、`PATCH /api/agents/{id}`、`POST /api/agents/{id}/archive`、`POST /api/agents/{id}/restore`（读：成员；写：`owner`/`admin`；归档已归档 / 恢复活跃返 `409`；预留 `OnAgentArchived` 同事务钩子给 T4）。
- 放开 `issue.assignee` 与 `workflow_steps.handler` 的 `agent` 类型校验（遵守 B4：在完成前序锁后再按 `id asc` 锁 `agents(9, FOR SHARE)` 校验同工作区且未归档；编辑其他字段时保留已有已归档负责人；`project.lead` 与 `squad` 保持 `400 not_supported_yet`；工作流自动交接在计划三仍仅对 `member` 生效）。

- [ ] **Step 1:** 写迁移 `017`、`018`、sqlc 查询、`make sqlc`；更新 `AGENTS.md` 锁序。
- [ ] **Step 2:** 实现 `RuntimeService`（含代次 CAS 与 `daemon_secret_hash` 绑定）、`AgentService`（含公开投影无密钥值、PATCH 键级增删、归档/恢复冲突与钩子）。
- [ ] **Step 3:** 在 `issue.go`、`issue_handoff.go`、`workflow.go`、`workflow_rules.go` 放开 `agent` 校验且满足 B4 锁序。
- [ ] **Step 4:** 补齐服务与 HTTP 测试（含代次乱序拒绝、归档冲突、密钥绝不回传、已归档不可新指派但旧指派可改标题、迁移 up/down/up）。
- [ ] **Step 5:** Commit `feat(server): add runtimes, agents and agent assignee support`

---

### Task 2 (Server): 技能库、导入源与智能体绑定

**Files:**
- Create: `server/migrations/019_skills.{up,down}.sql`
- Create: `server/pkg/db/queries/skills.sql`
- Create: `server/internal/service/skill.go`、`skill_import.go`、`skill_github.go`、`skill_test.go`
- Create: `server/internal/handler/skills.go`、`skills_test.go`
- Modify: `server/internal/handler/handler.go`、`respond.go`（技能导入路由放宽体上限至 16 MiB，其余 JSON 路由维持 64 KiB）

**Contracts:**
- 表：`skills`, `skill_files`, `agent_skills`（同前）；校验 `SKILL.md` ≤ 1 MiB、单附带文件 ≤ 1 MiB、最多 512 文件合计 ≤ 8 MiB、严格 UTF-8 与相对路径规范、禁止 `SKILL.md` 重复或路径别名冲突；验证/保留合法 `SKILL.md` frontmatter（I2）。
- 冲突策略（`on_conflict`）：`abort`（默认，409 `skill_name_conflict` 返回 `existing_id`）、`overwrite`（保留 ID 与 `agent_skills` 绑定原子替换）、`rename`（派生可用名）、`skip`。
- GitHub 导入（B8）：严格 `https://github.com/<owner>/<repo>(/tree/<ref>(/<path>)?)?`、无凭据/非标端口、固定 `api.github.com` 解析单一 commit SHA、禁用任意跳转、拒绝符号链接/子模块/截断树、流式限额、可注入 `http.Client`/baseURL（默认测试零外网）。ZIP/多文件上传流式防 ZIP slip、防 zip bomb、防符号链接。
- 锁序（B3）：绑定锁 `agents(9) → skills(10a) → agent_skills`；删除锁 `skills(10a) → skill_files / agent_skills`（不回锁 `agents`）。
- 导出 `ImportBundle(...)` 供 T6“从执行端复制”复用。

- [ ] **Step 1:** 写迁移 `019`、sqlc 查询与路径/ZIP/frontmatter 校验器。
- [ ] **Step 2:** 实现手动 CRUD、多文件更新/删文件、ZIP/目录上传导入、GitHub 导入与一键刷新、4 种冲突策略与智能体绑定。
- [ ] **Step 3:** 写测试（超限保留原版本、ZIP slip/bomb 拦截、SSRF/跳转拦截、mock GitHub 刷新保留绑定、4 种冲突策略）。
- [ ] **Step 4:** Commit `feat(server): add skills catalogue, import sources and agent bindings`

---

### Task 3 (Server): MCP 共享库与智能体私有 MCP 配置

**Files:**
- Create: `server/migrations/020_mcp_servers.{up,down}.sql`
- Create: `server/pkg/db/queries/mcp_servers.sql`
- Create: `server/internal/service/mcp.go`、`mcp_test.go`
- Create: `server/internal/handler/mcp.go`、`mcp_test.go`
- Modify: `server/internal/handler/handler.go`

**Contracts:**
- 表：`mcp_servers`、`agent_mcp_servers`、`agent_private_mcp_servers`；名称 `[A-Za-z0-9_-]{1,64}` 按 `-`/`_` 归一化唯一；`transport` ∈ `stdio|http`。
- **严格只写投影（B7）**：HTTP 列表/详情仅返 `{ id, name, transport, description, enabled?, assigned_agent_count?, env_keys, header_keys, updated_at }`，绝不返回 `command`/`args`/`env`/`url`/`headers` 原文；PATCH 支持保留未传字段与键级设值/清除。
- 锁序（B3）：绑定锁 `agents(9) → mcp_servers(10b) → agent_mcp_servers`；删除锁 `mcp_servers(10b) → agent_mcp_servers`。
- 内部快照读取 `LoadAgentMCPLayers(ctx, q, wsID, agentID)` 分别返回启用的工作区 MCP 列表与智能体私有 MCP 列表（供 T4 阶段 2 `REPEATABLE READ` 事务装配执行包，落实 B6）。

- [ ] **Step 1:** 写迁移 `020` 与 sqlc 查询。
- [ ] **Step 2:** 实现 `MCPService`（归一化名称冲突、只写投影、删除清绑定、`LoadAgentMCPLayers`）。
- [ ] **Step 3:** 补齐服务与 HTTP 测试（断言响应与实时事件零密钥泄露、两层配置分离）。
- [ ] **Step 4:** Commit `feat(server): add workspace and agent MCP configuration`

---

### Task 4 (Server): 运行队列、两阶段认领、运行令牌签发/吊销、重试与任务触发（分两笔提交）

**Files:**
- Create: `server/migrations/021_runs.{up,down}.sql`
- Create: `server/pkg/db/queries/runs.sql`
- Create: `server/internal/service/run.go`、`run_token.go`、`run_claim.go`、`run_test.go`
- Create: `server/internal/handler/runs.go`、`runs_test.go`
- Modify: `server/internal/service/issue.go`、`issue_move.go`、`activity.go`、`agent.go`
- Modify: `server/internal/handler/handler.go`（显式组装 `OnIssueDeleted` 阶段顺序 `6 → 7 → 11 → pins`）

**Contracts:**
- 迁移 `021` 一次建齐 5 张表：`runs`（含 `generation`、`retry_of_run_id` 部分唯一索引、活跃 `(workspace_id, agent_id, issue_id) WHERE status IN ('claimed','running')` 部分唯一索引）、`run_events`（唯一 `(run_id, seq)`）、`run_usage`（主键 `(run_id, provider, model)` + `observation_seq` 防乱序回退）、`run_tokens`（唯一 `token_hash`）、`agent_issue_sessions`（主键 `(agent_id, issue_id)`）。
- **提交 4a（生命周期、认领与令牌签发/吊销）**：
  - 认领严格遵守 B3 两阶段（阶段 1：`runtimes(8) → agents(9) → runs(11)` 校验代次/归档/并发槽位/单活跃会话，更新为 `claimed` 并在同事务签发 `bat_run_` 令牌；阶段 2：`READ ONLY REPEATABLE READ` 读齐整个 `protocol.RunExecutionBundle`，响应加 `Cache-Control: no-store`；无任务时返 `204`）。
  - `StartRun`（校验归属与代次，确认后才允许启动）、`HeartbeatRun`（更新 `last_heartbeat_at` 并返回 `{ status, cancel_requested }`）、`CancelRun`（成员取消并同事务吊销 `run_token`）。
  - 统一 `run:changed` 浏览器事件（仅含 `{ id, issue_id, agent_id, runtime_id, status }`，零密钥）。
- **提交 4b（任务触发、终结、自动重试、失败退回 `todo` 与删除/归档钩子）**：
  - 成员指派非 `backlog` 任务给活跃智能体或将已指派给活跃智能体的任务移出 `backlog` → 同事务入队（供 Plan 4 复用的统一入队方法 `EnqueueIssueRun`；运行令牌发起操作禁止自动入队）。
  - `FinishRun`（遵守 B4 锁序 `1 → 2 → 5 → 8 → 9 → 11`）：幂等拒覆盖已终态、吊销 `run_token`、若 `transient && attempt < 2` 插入重试 `attempt=2`、若无重试且任务无其他未终结运行且在 `in_progress` 则退回 `todo` 列顶并记 `status_changed (reason="run_failed")` 活动。
  - 显式串联 `OnAgentArchived`（`9 → 11`）与 `OnIssueDeleted`（`6 → 7 → 11 → pins`）。

- [ ] **Step 1:** 写迁移 `021` 与 sqlc 查询，`make sqlc`。
- [ ] **Step 2:** 实现提交 4a（生命周期、两阶段认领、`run_tokens` 签发/吊销、心跳/取消）+ 双事务屏障并发测试（并发认领、归档 vs 认领）。Commit `feat(server): add run lifecycle, coherent claim bundle and run token minting`。
- [ ] **Step 3:** 实现提交 4b（成员触发入队、终结/重试/退回 `todo`、显式删除钩子序）+ 双事务屏障测试（重复失败、退回 vs 重指派/移动、删任务 vs 置顶）。Commit `feat(server): add issue run triggers, automatic retry and failure rollback`。

---

### Task 5 (Server): 运行令牌鉴权（`RunPrincipal`）、字段级白名单与执行日志/用量/会话上报

**Files:**
- Modify: `server/internal/middleware/auth.go`、`workspace.go`、`csrf.go`（若有独立文件）
- Modify: `server/internal/service/actor.go`、`issue.go`、`issue_move.go`、`comment.go`
- Create: `server/internal/service/run_log.go`、`run_log_test.go`
- Create: `server/internal/handler/run_logs.go`、`run_token_auth_test.go`
- Modify: `server/internal/handler/handler.go`、`issues.go`、`comments.go`、`members.go`、`agents.go`

**Contracts:**
- **B1 + B2 完整落地**：
  - `AuthPrincipal` 拆分 `UserPrincipal` 与 `RunPrincipal{RunID, AgentID, IssueID, WorkspaceID}`；`RequireActor` 仅挂在精确枚举的白名单路由；`PATCH /api/issues/{issue}` **不向 `RunPrincipal` 开放**。
  - `RunPrincipal` 调用 `POST /api/issues`、`POST /api/issues/{issue}/move`、`POST /api/issues/{issue}/comments` 时严格校验字段范围与目标任务 ID、抑制自动入队，并在写事务内（锁定 `issues(5)`/`comments(6)` 后）对源 `runs(11)` 加 `FOR SHARE` 锁复核实时存活与令牌未吊销！
  - `RunPrincipal` 读取 `/api/members` 省略邮箱、读取 `/api/agents` 仅返展示字段。
- **执行日志、用量与会话上报（I3，PAT + 代次归属校验）**：
  - `POST /api/daemon/runs/{id}/events`（路由级 1 MiB 限额，按 `(run_id, seq)` 幂等插入，冲突不同内容报错，仅对新插入行发布 `run_event:created`，返回已确认最大连续 `acked_seq`）。
  - `POST /api/daemon/runs/{id}/usage`（按 `(run_id, provider, model)` 及单调 `observation_seq` 覆盖，不重复累加，区分未知与实测 0）。
  - `PUT /api/daemon/runs/{id}/session`（校验当前代次与活跃态，写 `runs.session_id` 与 `agent_issue_sessions`）。
  - 成员读：`GET /api/runs/{id}/events?after_seq=0&limit=200`（严格只返连续已落盘序号）、`GET /api/runs/{id}/usage`。

- [ ] **Step 1:** 实现 `RunPrincipal` 中间件、字段级白名单与写事务内 `runs(11) FOR SHARE` 即时吊销检查。
- [ ] **Step 2:** 实现幂等 `run_events` 批量上报、单调 `run_usage` 快照与 `agent_issue_sessions` 更新及读取接口。
- [ ] **Step 3:** 写完整 HTTP 权限矩阵与并发吊销测试 + 日志重放/乱序用量测试。
- [ ] **Step 4:** Commit `feat(server): add run principal allowlist, immediate revocation and run logs`

---

### Task 6 (Server): 执行端 WebSocket（`daemonws`）、代次回收/清扫器、受控 RPC 与浏览器实时事件（分两笔提交）

**Files:**
- Create: `server/internal/daemonws/hub.go`、`conn.go`、`hub_test.go`
- Create: `server/internal/service/daemon_rpc.go`、`run_sweeper.go`、`daemon_rpc_test.go`
- Create: `server/internal/handler/daemon_ws.go`、`daemon_rpc.go`、`daemon_ws_test.go`
- Modify: `server/internal/handler/handler.go`、`realtime.go`、`cmd/server/main.go`
- Modify: `server/internal/service/runtime.go`、`agent.go`、`skill.go`、`mcp.go`、`run.go`

**Contracts:**
- **提交 6a（代次回收、后台清扫器与 `daemonws.Hub`）**：
  - `GET /api/daemon/ws`（PAT + `X-Workspace-ID` + `runtime_id` + `generation` 校验归属，每条连接分配唯一 `conn_id` 防旧断连误删新连接）；支持 `daemon:heartbeat` ↔ `daemon:heartbeat_ack`、`daemon:task_available`、`daemon:cancel_run`。
  - `RunSweeper`（每 30s 扫描，无锁查候选再按 B4 锁序复核）：回收超 3 分钟无心跳或旧 `generation` 遗留的 `claimed`/`running` 运行；`POST /api/daemon/register` 替换代次后异步触发旧代次逐条回收；纳入 `cmd/server/main.go` 优雅关闭。
  - 补全 `runtime:changed`、`agent:changed`、`skill:changed`、`mcp:changed`、`run:changed`、`run_event:created` 浏览器实时事件发布（零密钥载荷）。
- **提交 6b（受控 RPC 端点）**：
  - `daemonws.Hub` 按 `(workspace_id, owner_user_id, runtime_id, generation, conn_id, request_id)` 关联 RPC，丢弃迟到/错配响应，离线返 `409 runtime_offline`。
  - `POST /api/runtimes/{id}/browse-dirs`（30s 超时，所有成员可用以浏览目录绑定项目）
  - `GET /api/runtimes/{id}/local-skills`（30s 超时，返回带 `candidate_id` 的列表）
  - `POST /api/skills/import/runtime`（`owner`/`admin`，传 `{ runtime_id, candidate_id, on_conflict? }`，取回技能包后走 T2 `ImportBundle`）
  - `POST /api/agents/generate`（`owner`/`admin`，90s 超时，传 `{ runtime_id, prompt }`，服务端附带有界工作区技能列表 ≤ 200 条并在返回前校验 `suggested_skill_ids` 与字段长度）。

- [ ] **Step 1:** 实现提交 6a（`daemonws.Hub`、`RunSweeper`、旧代次回收、浏览器实时事件）+ 并发/代次测试。Commit `feat(server): add daemon websocket hub, generation recovery and run sweeper`。
- [ ] **Step 2:** 实现提交 6b（4 个受控 RPC 端点 + 权限/超时/错配测试）。Commit `feat(server): add daemon-backed directory browse, skill copy and agent draft RPCs`。

---

### Task 7 (Protocol 轨道，Wave 1 与 T1 并发): 共享协议包 `server/pkg/protocol`

**Files:**
- Create: `server/pkg/protocol/messages.go`、`bundle.go`、`rpc.go`、`protocol_test.go`

**Contracts:**
- 零业务/DB/HTTP 依赖，定义全部稳定 JSON 契约（供 T4/T5/T6/T8/T9 共同导入）：
  - WS 信封与消息类型常量（`daemon:heartbeat`/`heartbeat_ack`/`task_available`/`cancel_run`/`rpc_request`/`rpc_response`）
  - 注册/代次/认领/启动/心跳（含 `cancel_requested`）/日志批量（含 `acked_seq`）/用量（含 `observation_seq`）/会话/终结载荷
  - `RunExecutionBundle`（分别携带 `WorkspaceMCPServers` 与 `AgentPrivateMCPServers`、`Skills` 含 `RelPath`+`Content`、`ProjectResources` 对齐真实 `repository`/`local_directory` 形状、`SessionID`、`RunToken`、`Issue`、`Agent`）
  - RPC 载荷：`BrowseDirsRequest/Response`、`ScanSkillsResponse`（含 `CandidateID`）、`ReadSkillRequest/Response`、`GenerateAgentRequest/Response`、`RPCError`。

- [ ] **Step 1:** 实现全部结构体、常量与 JSON 往返/未知字段容错测试。
- [ ] **Step 2:** Commit `feat(protocol): define daemon websocket, execution bundle and RPC contracts`

---

### Task 8 (Agent 轨道，Wave 2 与 T2 并发，依赖 T7): 统一 CLI 适配器与 Pi 1.6.1 实现

**Files:**
- Create: `server/pkg/agent/adapter.go`、`errors.go`、`redact.go`、`redact_test.go`
- Create: `server/pkg/agent/pi/pi.go`、`stream.go`、`mcp.go`、`extension.go`、`baton-tools.ts`（`//go:embed`）、`pi_test.go`、`smoke_test.go`（`//go:build real_agent_smoke`）

**Contracts:**
- `agent.Adapter`：`Kind()`, `Probe(ctx)`, `Start(ctx, RunOptions)`, `GenerateDraft(ctx, GenerateOptions)`。
- **B6 权威 MCP 合并**：`PrepareRunEnv(...)` 读取本机 `~/.pi/agent/mcp.json` 与仓库 `.pi/mcp.json`（含 metadata-only 覆盖），再叠加 `WorkspaceMCPServers`、再叠加 `AgentPrivateMCPServers`（按 `-`/`_` 归一化名整条替换）；生成 `0700` 临时 `PI_CODING_AGENT_DIR`（仅链接/复制 `auth.json`、`models.json`、`models-store.json`，写 `0600` 合并后的 `mcp.json`，不共享可写 settings/extensions/未受控 OAuth）；启动 Pi 传入 `--no-approve`、`--extension builtin:mcp`、`-e <temp>/baton-tools.ts` 及显式 `--skill <path>`（覆盖仓库技能与注入技能）。
- **B7 + B9**：显式构造子进程环境（剥离 daemon 凭据，禁止覆盖 `BATON_*`/`PI_*`/`LD_*`/`DYLD_*`）；跨 chunk 流式脱敏器（替换已知密钥值 + `bat_`/`bat_run_` 模式）；严格 `custom_args` 白名单；任务正文走有界 stdin，智能体指令走 `--append-system-prompt`；`GenerateDraft` 用干净空目录 + `--no-session --no-tools --no-mcp --no-extensions --no-skills --no-context-files --no-approve`。
- **I1 + I3**：严格按 LF 解析 Pi 1.6.1 JSONL（`session`、`message_update`、`message_end`、`tool_execution_*`、`agent_end`、`agent_settled`）；以最终助手停止/错误态 + `agent_settled` + 退出码判 `completed`/`failed(transient|permanent)`，不把无害 stderr 警告判为失败；嵌入式 `baton-tools.ts` 仅做 type-only 导入 `@earendil-works/pi-coding-agent` + `typebox`，注册 5 个工具并调用 Baton HTTP API（状态更新走 `POST /api/issues/{issue}/move`）。
- 全部默认测试使用假可执行文件，绝不调用本机真实 `pi`。

- [ ] **Step 1:** 实现 `pkg/agent` 接口、错误分类、跨 chunk 脱敏器与测试。
- [ ] **Step 2:** 实现 `pkg/agent/pi`（MCP 4 层合并与 `--no-approve` 启动、JSONL 流解析、嵌入式 `baton-tools.ts`、`GenerateDraft`、进程组取消）。
- [ ] **Step 3:** 写全面测试（4 种 MCP 赢家含仓库同名碰撞与 `enabled:false`、跨 chunk 密钥脱敏、取消杀进程组、大行 JSONL、假 Pi 全事件流）。
- [ ] **Step 4:** Commit `feat(agent): add uniform agent adapter, secret redactor and Pi 1.6.1 implementation`

---

### Task 9 (Daemon/CLI 轨道，在 T6/T7/T8 之后，可与 Web T10–T14 并发；分两笔提交): `baton daemon` 与 CLI 扩展

**Files:**
- Create: `server/internal/daemon/{daemon,client,ws,workspace,skills,dirlock,rpc,lockfile}.go` + 对应测试
- Create: `server/internal/cli/{daemon,skill,daemon_test}.go`
- Modify: `server/internal/cli/{root,client,issue,issue_test}.go`

**Contracts:**
- **提交 9a（目录/工作树/技能清册与单进程锁）**：
  - `lockfile.go`：单进程 `daemon.lock`（flock）。
  - `dirlock.go`：规范路径写锁覆盖 `in_place`、worktree、scratch 三类，支持 `ctx` 取消立即退出等待。
  - `workspace.go`（B9）：对齐计划二 `repository`（多仓库按 `position, id` 选第一条；复验 URL/ref、`git --` 与受限传输协议；裸镜像缓存 + 复用兼容脏 worktree）与 `local_directory`（复检允许浏览根目录，跨机器不匹配报 `machine_mismatch` 永久失败）。
  - `skills.go`（B9 + I2）：先写 `<dataDir>/manifests/<run-id>.json`，再以 `os.OpenRoot` + `O_CREATE|O_EXCL` 注入 `.pi/skills/<unique-dir>/`，自动补全/唯一化 `SKILL.md` frontmatter `name` 避免 Pi 忽略重复名，清理时核验归属不删用户文件与非空目录。
- **提交 9b（执行端主循环、RPC 与 CLI 扩展）**：
  - `baton daemon start [--max-concurrency N] [--data-dir PATH] [--machine-name NAME] [--browse-root PATH]`：持久化 `machine_id` 与 `daemon_secret`，每次启动生成新 `boot_id` 注册拿 `generation`，WS 15s 心跳 + 30s 兜底轮询 + 15s 活跃运行 HTTP 心跳（识别 `cancel_requested` 断网也能取消等待或进程组）、`Start` 确认后再启动 Pi、单有序发送协程批量上报脱敏后 `run_events`（等待 `acked_seq`）、上报 `run_usage` 与 `session_id`、优雅退出。
  - RPC：`fs.list_dirs`（`os.OpenRoot` 防逃逸、限 500 项）、`skills.scan`/`skills.read`（不透明 `candidate_id`）、`agent.generate`。
  - CLI：`BATON_RUN_TOKEN` 严格独立解析不读 `~/.baton/config.json`（B2）、`baton issue status` 在运行令牌下改走 `POST /api/issues/{issue}/move`（B1）、脱敏覆盖 `bat_run_`、`baton skill import <path-or-zip>`。

- [ ] **Step 1:** 实现提交 9a（单进程锁、规范目录锁、worktree/本地目录准备、技能清册与 frontmatter 唯一化）+ 测试。Commit `feat(daemon): add workspace preparation, canonical locking and skill manifest manager`。
- [ ] **Step 2:** 实现提交 9b（daemon 主循环/心跳/取消/有序上报/RPC + CLI `daemon start`/`skill import`/`BATON_RUN_TOKEN`）+ 假服务端+假 Pi 集成测试。Commit `feat(daemon): add baton daemon runner, RPC handlers and run-token CLI support`。

---

### Task 10 (Web 轨道，可与 T9 并发): `packages/core` 新领域模型、API 客户端与实时同步

**Files:**
- Create: `packages/core/{runtimes,agents,skills,mcp,runs}/{schema,queries,mutations,index}.ts` + 单元测试
- Modify: `packages/core/api/client.ts`、`packages/core/workspace/work-keys.ts`、`packages/core/realtime/sync.ts`、`packages/core/index.ts`

**Contracts:**
- 严格遵循 `packages/core` 边界与 zod 解析；所有敏感只写对象（`Agent`、`MCPServer`）按公开投影解析；`run_events` 支持 `after_seq` 增量拉取；`realtime/sync.ts` 接入 `runtime:changed`、`agent:changed`、`skill:changed`、`mcp:changed`、`run:changed`（带 `issue_id`/`agent_id`/`runtime_id` 精确失效）与 `run_event:created`。

- [ ] **Step 1:** 实现 5 个核心模块与实时同步 + Vitest 测试。
- [ ] **Step 2:** Commit `feat(core): add runtimes, agents, skills, mcp and runs client and cache sync`

---

### Task 11 (Web 轨道，串行于 T10 后): 智能体管理、一句话生成与运行时页面

**Files:**
- Create: `packages/views/agents/{agents-page,agent-detail-page,agent-form,generate-agent-dialog,agents.test}.tsx`
- Create: `packages/views/runtimes/{runtimes-page,runtimes.test}.tsx`
- Create: `apps/web/app/[slug]/{agents/page,agents/[id]/page,runtimes/page}.tsx`
- Modify: `packages/views/layout/app-shell.tsx`、`packages/views/i18n/zh.ts`、`packages/views/error-message.ts`、`packages/views/index.ts`

**Contracts:**
- 活跃/已归档切换、运行时在线状态展示、只写 `env_vars` 键管理（新增/替换/清除）、`custom_args` 列表、归档/恢复确认、非管理员只读；“一句话生成智能体”在有在线运行时开放，生成草案回填表单并附带建议技能供审查保存（保存时一并绑定建议技能），失败/超时不丢用户输入。

- [ ] **Step 1:** 实现页面、路由、中文文案与 Vitest 测试。
- [ ] **Step 2:** Commit `feat(web): add agents management, AI draft generation and runtimes pages`

---

### Task 12 (Web 轨道，串行于 T11 后): 技能库（四种导入 + 冲突处理）与 MCP 配置页面

**Files:**
- Create: `packages/views/skills/{skills-page,skill-detail-page,skill-import-dialog,skills.test}.tsx`
- Create: `packages/views/mcp/{mcp-settings-page,agent-mcp-panel,mcp.test}.tsx`
- Create: `apps/web/app/[slug]/{skills/page,skills/[id]/page,settings/mcp/page}.tsx`
- Modify: `packages/views/agents/agent-detail-page.tsx`、`packages/views/i18n/zh.ts`、`packages/views/index.ts`

**Contracts:**
- 技能手动编辑与附带文件增删改、本地文件夹/ZIP 导入、GitHub 网址导入与一键刷新、在线执行端扫描勾选复制；醒目信任提示（执行端无沙箱）；4 种冲突策略弹窗；MCP 工作区共享库只写表单（不回显密钥）与智能体详情页技能/MCP 绑定启停及私有 MCP 管理。

- [ ] **Step 1:** 实现技能与 MCP 页面、绑定面板与 Vitest 测试。
- [ ] **Step 2:** Commit `feat(web): add skills catalogue, import workflows and MCP configuration UI`

---

### Task 13 (Web 轨道，串行于 T12 后): 任务/看板/工作流/项目接入智能体与在线目录选择器

**Files:**
- Create: `packages/views/projects/local-dir-picker-dialog.tsx`
- Modify: `packages/views/issues/{create-issue-dialog,issue-card,issue-sidebar,issue-display,comment-thread,timeline,build-timeline,issue-page}.tsx`
- Modify: `packages/views/settings/{workflow-editor,workflow-step-fields}.tsx`
- Modify: `packages/views/projects/resources-panel.tsx`
- Modify: `packages/views/i18n/zh.ts` + 对应测试

**Contracts:**
- 新建任务弹窗、任务侧边栏、任务卡片、评论作者、工作流步骤编辑器全面支持显示与选择活跃智能体（归档智能体不可新选但历史可见；`project.lead` 保持仅成员）。
- 任务时间线融合展示运行记录（状态徽章、触发来源、跳转日志详情、`run_failed` 退回说明）。
- 项目资源面板接入“从在线执行端选择本地目录”弹窗（逐级浏览、请求序号防乱序、离线提示）。

- [ ] **Step 1:** 补齐智能体接入、时间线运行条目与目录选择弹窗 + Vitest 测试。
- [ ] **Step 2:** Commit `feat(web): integrate agents across issues, workflows and add daemon folder picker`

---

### Task 14 (Web 轨道，串行于 T13 后): 执行日志与运行详情页

**Files:**
- Create: `packages/views/runs/{run-detail-page,run-list-section,runs.test}.tsx`
- Create: `apps/web/app/[slug]/runs/[id]/page.tsx`
- Modify: `packages/views/issues/issue-page.tsx`、`packages/views/i18n/zh.ts`、`packages/views/index.ts`

**Contracts:**
- 任务页内嵌运行历史列表（活跃置顶），运行详情页 `/[slug]/runs/[id]` 展示实时消息流、可折叠工具调用（工具名/参数/输出/耗时/截断提示）、用量汇总、重试关联、失败原因与“停止运行”按钮；断线重连后按 `after_seq` 翻页追平全部缺失日志。

- [ ] **Step 1:** 实现运行列表与实时日志页 + Vitest 测试。
- [ ] **Step 2:** Commit `feat(web): add live execution logs and run detail page`

---

### Task 15 (全栈集成): 端到端测试（假 Pi + 真 Daemon + 真服务端 + 真浏览器）与文档更新

**Files:**
- Create: `e2e/support/{fake-pi.mjs,daemon.ts}`
- Create: `e2e/agents-and-runs.spec.ts`
- Modify: `README.md`、`AGENTS.md`（按需更新最终规范与文档）

**Contracts:**
- 独立临时 `HOME`/data-dir、独立 PAT、显式假 Pi 二进制路径（绝不调用本机真实 `pi`）、清理全部子进程组；覆盖：
  1. 启动真实 `baton daemon start` → 运行时页在线 → 在线目录选择器绑定本地目录。
  2. “一句话生成智能体”经假 Pi 返回草案并保存 → 导入技能（含冲突与安全提示）并绑定 → 配置工作区 MCP 并分配。
  3. `backlog` 任务指派智能体不触发 → 移出 `backlog` 自动入队并执行 → 假 Pi 用注入的 `BATON_RUN_TOKEN` 调 `baton issue comment add` 与 `baton issue status` → 浏览器不刷新看到实时执行日志、智能体评论与卡片流转到 `in_review`。
  4. 运行中点击“停止运行”取消；临时故障自动重试 1 次后失败把 `in_progress` 退回 `todo`；归档智能体取消排队运行且不可新选。
- 全量验证：`BATON_E2E_SERVER_PORT=28080 make check` 通过且 E2E 连续三次全绿。

- [ ] **Step 1:** 搭建 E2E 假 Pi 与 daemon 生命周期辅助。
- [ ] **Step 2:** 实现并跑通 `e2e/agents-and-runs.spec.ts`（连续 3 次全绿）。
- [ ] **Step 3:** 更新 `README.md`，跑通全量 `make check`。
- [ ] **Step 4:** Commit `test: add end-to-end agent, skill, mcp and daemon run coverage`
