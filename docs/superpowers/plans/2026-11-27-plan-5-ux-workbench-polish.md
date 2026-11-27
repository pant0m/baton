# Plan 5：工作台体验与交互打磨计划

> **目标**：基于 Plan 1–4 已完成的业务闭环，修复实机体验清单（`.superpowers/sdd/2026-11-27-user-experience-audit.md`）暴露的界面与交互短板，把接力从“功能全通的工程原型”打磨成“顺手的多智能体工作台”。
>
> **红线与原则**：
> - 保持 `@baton/ui` 设计令牌与语义色；中文文案集中在 `packages/views/i18n/`；分层 `views → core + ui`、`handler → service → sqlc` 不变；状态仓库只放 `packages/core`，`packages/ui` 不含业务逻辑、不引用 `core`、不内置中文文案（文案由调用方以 props 传入）。
> - 与设计文档第 6 节「不做」清单冲突的条目已移出本计划（见文末「已移出」）。
> - 每个任务带验证与自动化回归测试；修 bug 先写会失败的回归测试；用户可见行为变化在同一次改动里更新 README。
> - 每个任务标注来源：**[审计 #n]** 为体验清单条目，**[扩展]** 为审计之外、经用户确认的增强。
>
> **评审记录**：2026-11-27 由 8 个只读评审 + 8 个对抗复核逐项对齐代码，结论已并入下文。

---

## 已确认的决策（2026-11-27）

| 事项 | 决定 |
| --- | --- |
| 模型列表服务端缓存 | 对齐参考项目做 SWR，**仅进程内内存**，不做 Redis |
| T1.3 范围 | 图标与激活态 + 窄屏抽屉 + 桌面折叠（偏好持久化）全做 |
| 与设计文档 §6「不做」冲突项 | 全部移出 Plan 5，设计文档不变 |
| 提交 | 在 `plan-5-ux-workbench-polish` 分支本地提交，一次提交只做一件事，不 push |

## Phase 2 / 3 待决事项的取舍（2026-11-27，用户要求连续开发完本轮，按推荐项执行，可随时调整）

| 待决 | 取舍 |
| --- | --- |
| T2.1 历史轮次用时 / Token | (a) 只给进行中的轮次显示用时，历史轮次显示时间与复制，不扩接口 |
| T2.3 活跃运行请求合并 | (b) 保持 3 个查询 |
| T2.3 执行汇总 | (c) 推迟到「用量分析」，本轮不做 |
| T2.4 紧凑工具栏 | 任务页与项目页共用同一紧凑工具栏（同一组件，不分叉） |
| T3.1 引导任务 | (a) 引导页建好工作区后用普通接口创建，文案放 i18n；不做随机工作区名称 |
| T3.2 离线运行时 | (a) 只在界面默认隐藏离线运行时（可切换显示），不新增删除接口 |

## 实施默认值（评审推荐，未单独询问，如需调整随时提出）

- 弹窗：`Dialog` 增加 `size: "md" | "lg"` 与 `DialogForm` / `DialogBody` / `DialogFooter` 部件；技能导入弹窗从 `max-w-xl` 并入 `lg`。
- Combobox：在弹窗内**就地展开**的列表面板（绝对定位会被 `overflow-y-auto` 裁切；挂到 `body` 会落在模态遮罩之下不可交互；Popover API 在 jsdom 中无法测试）；输入框文本即取值，列表为建议；列表展开时 Esc / Enter 只作用于列表（`preventDefault`），并忽略输入法组合中的按键。
- 新建智能体：非编辑态、未指定 `draftRuntimeId` 时默认选中第一个在线运行时；编辑态保持原绑定（含「未绑定运行时」）。
- 切换运行时不清空已填模型；不在新运行时列表中的值以中性提示标注。
- 强制刷新参数为 `refresh=true`（与 `include_archived` 一致，其他取值返回 400）。
- 导航图标为自绘内联 SVG，放 `packages/ui`；现有「小队」「对话」两个图标同样重绘。
- 默认工作流只在展示层显示「默认工作流」，种子数据与迁移不变。
- 开发态 WebSocket 告警：只排查并记录结论，不改代码（见 T1.4）。

---

## 阶段总览

| 阶段 | 主题 | 范围 |
| --- | --- | --- |
| **Phase 1** | 弹窗修复、模型选择升级、壳层导航统一、细节清理 | Server（模型缓存）+ Core + UI + Views |
| **Phase 2** | 对话 / 智能体 / 任务 / 项目四个高频页重排 | 以 Views 为主，若干待决的跨层扩展 |
| **Phase 3** | 新手引导与运行时接入、离线清理 | Server + Core + Views，含待决事项 |
| **Phase 4** | 进阶迭代（按需立项） | 见下 |

依赖顺序：T1.1 → T1.2（Combobox 依赖弹窗结构）；T1.3 → T2.1 / T2.3（全高布局依赖壳层滚动模型）；T1.4 的按钮样式与 T1.3 共用 `NavigationLink` 外观选项。

---

## Phase 1

### T1.1 统一可滚动弹窗布局，修复「新建小队」底栏遮挡 [审计 #1]
- **根因（已在 Chromium 实测）**：`SquadForm` 把 `<fieldset>` 当滚动容器（`squad-form.tsx` 中 `overflow-y-auto` 在 fieldset 上），它的高度只来自 max-height 弹窗里的 flex 收缩，此时 fieldset 的滚动框永远不生效（`scrollTop` 恒为 0）。内容溢出到 sticky 底栏下方，1280×800 下「队长」被盖住，760×700 与 1280×720 下成员区完全无法到达。`AgentForm` 同根因，修复目前只在未提交改动里。
- **改造**：
  - `packages/ui/components/dialog.tsx`：弹窗改为 `open:flex` 纵向布局 + `max-h-[85vh]`，标题 `shrink-0`；新增 `size` 与 `DialogForm` / `DialogBody`（`div.min-h-0.flex-1.overflow-y-auto.p-1`）/ `DialogFooter`（非 sticky、`shrink-0`）。未使用部件的旧弹窗继续整体滚动，不受影响。
  - 迁移：`squads/squad-form.tsx`（弹窗分支；内联编辑分支保持原样）、`agents/agent-form.tsx`、`agents/generate-agent-dialog.tsx`、`skills/skill-import-dialog.tsx`（去掉全部 `[&>dialog]` 选择器）；`issues/create-issue-dialog.tsx` 为一致性迁移（它本身没坏）。
  - 错误提示放在 `DialogBody` 与 `DialogFooter` 之间，始终可见。
- **验证**：先写 e2e 几何回归（在当前代码上失败）：1280×800 与 760×700 下打开「新建小队」和智能体草案审阅弹窗，滚到最后一个控件后断言弹窗自身无溢出、标题/目标控件/提交按钮均可被点中；`grep -rn '\[&>dialog' packages apps` 无结果。jsdom 不做布局断言。

### T1.2 模型发现：服务端 SWR 缓存 + 可搜索模型选择器 [审计 #2]
- **问题**：每次打开表单都现场触发 `pi --mode rpc` 探测；49 个模型放在原生 `<select>` 里无法搜索；新建时默认「未绑定运行时」。
- **已有首版（未提交，纳入本任务并修正）**：`models.list` 守护进程 RPC、`GET /api/runtimes/{id}/models`、core 客户端/schema/查询键与 `runtime:changed` 失效、`AgentForm` 下拉初版。需修正：`models.go` 未 gofmt；守护进程丢弃了 `models.list` 失败原因，需写入执行端日志（已脱敏）；探测补 `--no-approve` 并在临时目录运行，与其他 Pi 调用一致；`fake-pi.mjs` 的 `--no-session` 放宽只适用于探测；补齐 Pi 协议参数、失败路径、守护进程分发与 handler 错误映射测试。
- **后端（`server/internal/service/daemon_rpc.go`、`server/internal/handler/daemon_rpc.go`）**：
  - `RuntimeModels` 增加进程内 SWR 缓存，按 `(workspace_id, runtime_id)` 存一份快照并记录 `generation`、获取时间；generation 不一致视为未命中，由下一次成功探测覆盖；运行时不存在时删除条目，内存有界。
  - 60 秒内直接命中；60 秒到 24 小时之间立即返回旧快照，并在后台刷新，同一运行时同一时刻只跑一个探测；后台探测脱离请求上下文（`context.WithoutCancel` + 超时），刷新前后校验 generation；探测失败不覆盖有效快照。
  - `?refresh=true` 绕过缓存同步实时探测，成功后写入缓存。
  - 时钟可注入，后台任务可等待，便于测试。
- **前端 Core**：`listRuntimeModels(runtimeId, { refresh?, workspaceId? })`；缓存策略（`staleTime`、不自动重试 502/504）放进 `runtimeModelsQueryOptions`；强制刷新做成 mutation，成功后 `setQueryData` 写回同一个查询键，`runtime:changed` 失效逻辑不变。
- **前端 UI（`packages/ui/components/combobox.tsx`）**：通用可搜索组合框，WAI-ARIA combobox 1.2（`aria-activedescendant`、`aria-expanded`、`aria-controls`），支持分组、键盘上下选择、Enter 确认、Esc 只关列表、外部点击收起、自由输入项、空/加载状态与尾部操作位（刷新按钮）；所有文案由调用方传入。
- **前端 Views（`agents/agent-form.tsx`）**：所有状态（未绑定、离线、加载、失败、空列表、已加载）使用同一个 Combobox，不再在 `<input>` 与 `<select>` 之间切换，删除「手动输入 / 从列表选择」切换；按 Provider 分组显示友好名与 ID；输入不在列表中的值时出现「使用自定义模型：<输入值>」；顶部固定「使用运行时默认模型（<defaultModel>）」（存空字符串）；新建时预选第一个在线运行时。
- **验证**：Go 单测覆盖命中、过期后台刷新、并发只探测一次、失败保留旧快照、generation 变化失效、`refresh=true` 与非法取值 400；Vitest 覆盖 core 端点与解析、组合框键盘与可访问性、自定义值、强制刷新与在线运行时预选（含编辑未绑定智能体保持未绑定）；README 智能体配置一节同步更新。

### T1.3 左侧壳层导航统一、窄屏抽屉与桌面折叠 [审计 #8] + [扩展]
- **现状**：仅「小队」「对话」带图标；`NavigationLink` 默认带下划线，激活态只做精确匹配；`< md` 时 `<aside>` 堆在 `<main>` 上方。
- **改造**：
  - **T1.3a 图标与激活态**：`packages/ui/components/icons.tsx` 提供统一的 `Icon` 外壳与自绘图形；`NavigationLink` 增加可选外观（`variant: "inline" | "nav" | "button"`）与匹配方式（`match: "exact" | "section"`），默认值不变；导航项整行圆角、悬停 `bg-canvas`、激活 `bg-info-surface` + 加粗；区段匹配规则为纯函数放 `packages/core/paths`（`pathname === href || startsWith(href + "/")`）。置顶链接同样采用 `nav` 外观但保持精确匹配。
  - **T1.3b 窄屏抽屉**：`< md` 改为紧凑顶部栏（工作区名 + 菜单按钮）+ 基于原生 `<dialog>` 的左侧抽屉（`packages/ui`），触发按钮带 `aria-expanded` / `aria-controls`，Esc 关闭、焦点进出可控、路由切换自动收起；导航主体只渲染一份。
  - **T1.3c 桌面折叠**：折叠偏好存 `packages/core` 的 Zustand 持久化仓库（全局键 `baton.sidebar`，存储由 `apps/web` 注入），views 提供 provider；折叠后只显示图标，文字保留为 `sr-only` 以保持可访问名称；不提供快捷键。
  - 桌面侧栏改为 `sticky` 独立滚动，为 T2.1 全高布局打底。
- **验证**：core 单测覆盖匹配矩阵与折叠仓库持久化；`layout.test.tsx` 覆盖 `aria-current`、抽屉开关与折叠；e2e 现有导航定位（`workspaceNav`、单个 `main`、单个退出按钮）保持通过；643×800 与 1280×800 实机走查。README 导航描述同步更新。

### T1.4 细节一致性 [审计 #9 #10 #3]
- **工作流设置页（`settings/workflows-page.tsx`、`settings/workflow-editor.tsx`）**：「新建工作流」用 `NavigationLink variant="button"`（保持链接语义）；默认工作流通过 `workflowDisplayName()` 显示「默认工作流」（列表与编辑器标题），提交与删除仍使用原始名称。
- **项目资源面板（`projects/resources-panel.tsx`）**：运行时数据已加载且没有在线运行时时才显示「连接机器后，可从该机器添加本地目录。」。
- **开发态 WebSocket 告警**：评审已确认开发代理能正常转发 WebSocket 升级，告警来自 React StrictMode 在开发态挂载两次、关闭了尚在连接中的 socket，属开发态良性现象，功能不受影响；计划中“延迟一个微任务再 close”无法消除它。结论记入 README 开发说明，不改代码。
- **验证**：`workflows.test.tsx` 断言默认行显示「默认工作流」、保存仍提交 `Default`、所有者可见指向新建页的「新建工作流」链接；`resources-panel.test.tsx` 断言有在线运行时时提示隐藏、离线或无运行时时显示。

### Phase 1 提交顺序
1. `fix(ui)`：弹窗部件与表单弹窗迁移（含 e2e 回归，含 AgentForm 布局修复）
2. `feat(server)`：`models.list` 守护进程 RPC 与模型列表接口（首版修正）
3. `feat(server)`：模型列表 SWR 缓存与 `refresh=true`
4. `feat(core)`：运行时模型查询、解析与强制刷新
5. `feat(ui)`：Combobox
6. `feat(views)`：智能体表单模型选择器与在线运行时预选
7. `feat(ui)` / `feat(views)`：导航图标、链接外观与激活态 → 窄屏抽屉 → 桌面折叠
8. `fix(views)`：工作流设置页与资源面板细节；`docs`：WebSocket 告警说明

---

## Phase 2：核心工作面重排（开工前逐项确认待决事项）

### T2.1 私密对话两栏全高工作台 [审计 #5]
- 文件：`packages/views/chats/*`，新增 `apps/web/app/[slug]/chats/layout.tsx` 承载两栏，`layout/app-shell.tsx` 为对话路由提供固定高度、无内边距的 main（依赖 T1.3）。
- 已存在、只需重排的能力：对话重命名、归档/恢复/删除、`Cmd/Ctrl + Enter` 发送（含输入法保护）。
- 顶栏：保留运行端「机器名（所有者）」的紧凑标识（Plan 4 的信任边界要求），只去掉重复的那句说明；未绑定 / 不可用提示移到输入框旁。
- 模型徽章使用 `agent.model`，为空时显示默认模型文案，无需新接口。
- 开场建议芯片：静态 i18n 文案，只填入输入框。
- **待决**：历史轮次的「用时 / Token」没有数据源——(a) 仅当前进行中的轮次显示用时，历史轮次只显示时间与复制；(b) 扩展对话详情接口返回本人范围的运行耗时与用量（跨层，需先设计）。
- **验证**：更新 `chats.test.tsx` 与 e2e 对话用例；README 对话一节同步。

### T2.2 智能体详情页高频入口与近期运行 [审计 #4]
- 「发起私密对话」：打开抽出的 `chats/new-chat-dialog.tsx` 并预选该智能体（保留运行端披露与在线校验），服务端确认后再跳转。
- 「指派任务」：`CreateIssueDialog` 增加 `initialAssignee`，智能体页自行加载所需数据；已归档智能体隐藏按钮。
- 近期运行：`GET /api/runs?agent_id=<id>&limit=10`，服务端只返回任务运行（私密对话运行按设计永不出现，不加客户端标识）；「正在运行」另用 `status=running` / `claimed` 查询；任务编号通过逐条 `issueQueryOptions` 获取（≤10 条）。
- 右侧属性栏多为现有字段重排；新增在线状态点需要新增语义色令牌并保留文字。
- **验证**：`agents.test.tsx`、`create-issue-dialog.test.tsx`。

### T2.3 任务详情页去重与双栏 [审计 #7]
- 3 个活跃状态查询并不冗余：它们保证第一页（50 条）之外的活跃运行仍可见（有测试锁定）。`include_active` 参数不存在。
- **待决**：(a) 服务端支持多值 `status=queued,claimed,running`，减为 2 个请求（跨层，需先设计）；(b) 保持现状。
- 去掉「运行记录」整块后，时间线运行卡片需接管：状态、智能体、尝试次数、触发方式、失败原因、停止、日志链接与「加载更多运行」。
- 评论框吸底与回底按钮保留；**不做**发送前 @ 预览（设计文档 §6）。
- **待决**：执行汇总——(a) 新增按任务聚合的用量接口，费用标注为 CLI 上报值，缺失时标「部分/未知」；(b) 只显示 Token；(c) 推迟到「用量分析」。
- 文件：`issues/issue-page.tsx`、`issues/timeline.tsx`、`issues/build-timeline.ts`、`issues/issue-sidebar.tsx`、`runs/run-list-section.tsx`、`packages/core/runs/*`。

### T2.4 项目页画布优先
- 实际文件为 `packages/views/projects/project-page.tsx`（不是 `project-detail-page.tsx`）；工具栏属于共享的 `issues/issues-page.tsx` 与 `issues/issue-filters.tsx`。
- 左侧看板/列表 + 右侧可折叠属性栏（折叠状态仅本页会话内保留）；容器放宽到 `max-w-5xl` 以上。
- **待决**：紧凑单行工具栏只用于项目页，还是同时用于任务页。

---

## Phase 3：冷启动与运行时管理（开工前逐项确认待决事项）

### T3.1 工作区创建与新手引导
- 表单实际在 `packages/views/onboarding/onboarding-page.tsx`，网址名与任务前缀联动已存在；本任务只增加 `XXX-1` 编号预览。
- **待决**：引导任务的创建方式——(a) 引导页在建好工作区后通过普通接口创建，文案放 i18n（推荐）；(b) 服务端在创建事务内写入，需要服务端中文文案（与 AGENTS.md 冲突）且会改动大量编号相关测试；(c) 不建任务，看板空态给出引导。另：是否保留「随机工作区名称」（评审建议不做）。
- 创建后默认落在看板（现有行为，不影响 e2e 共享注册流程）。

### T3.2 运行时接入向导与离线清理 [审计 #6]
- 接入弹窗命令顺序：（必要时）`baton config set app_url/server_url` → `baton login`（另一台机器用 `baton login --token` + 令牌页链接）→ `baton workspace use <slug>` → `baton daemon start`；命令由纯函数生成并有单测。成功判定：打开弹窗时记录在线运行时 ID，出现新的在线运行时即成功。
- 文案沿用现有术语「运行时」与「执行端」。
- **待决**：(a) 仅在界面隐藏离线运行时；(b) 新增 `DELETE /api/runtimes/{id}`。若选 (b)：单事务按 `runtimes → agents → runs` 加锁，在线返回 `runtime_online`，有认领/运行中任务返回 `runtime_in_use`；排队运行是阻止删除还是随智能体下次绑定继续执行需确认；绑定的智能体在服务端同事务内解绑，确认弹窗列出受影响智能体（含已归档）；同机执行端重启后会以新 ID 重新出现，需在弹窗与 README 说明；提交后发布 `runtime:changed` 与 `agent:changed`；新增错误码与 i18n；锁顺序写入 AGENTS.md。

---

## Phase 4：进阶迭代

2026-11-27 用户要求继续，T4.1、T4.2 本轮实施；T4.3 需先修订设计文档，暂不实施。

### T4.1 智能体分步向导与对话式生成
- 仅新建流程分步（编辑仍为单页表单）：① 选择运行时（显示在线状态，可选「暂不绑定」）→ ② 身份与指令（名称、描述、指令、模型、思考级别、并发、自定义参数、环境变量）→ ③ 完成：保持现有技能绑定结果与重试，并提供「发起私密对话」「指派任务」「查看智能体」。可返回上一步，已填内容保留；每步校验通过才能前进。
- 「一句话生成智能体」改为左右两栏：左侧是本次生成的请求记录与输入框，右侧是可编辑草稿。第一次发送生成草稿，之后的每条消息在当前草稿基础上修改。
- 修改需要跨层：`POST /api/agents/generate` 增加可选的当前草稿（名称、描述、指令、建议技能），经协议传给执行端，执行端在生成提示中要求按请求修改该草稿；草稿各字段沿用已有长度上限，`prompt` 仍为 1–8000 字符。
- 草稿右栏的手动修改优先：再次生成时以右栏当前内容为基础。

### T4.2 运行日志分栏时间线（`packages/views/runs/`）
- 顶部摘要：状态、总耗时（进行中时实时计时）、Token 合计与费用（CLI 上报值，缺失时标注）。
- 宽屏左右两栏：左侧步骤列表（助手回复、思考、工具调用、状态、错误），每步显示开始时间与耗时，可按类型筛选；右侧显示所选步骤的完整内容，工具调用显示参数与结果。默认选中最后一步；运行中新步骤到达时，若用户正停在最后一步则跟随。窄屏为单栏列表，点开后展开详情。
- 继续使用现有事件、用量接口与 `assembleLog` 的组装逻辑，不新增接口。

### T4.3 项目本地目录 worktree 模式（暂缓）
- 服务端与执行端已支持 `mode=worktree`，界面始终发送 `in_place`。开放前需先修订设计文档 §4.2 / §5.3，并单独设计未提交改动回放与产物保护。

## 已移出（与设计文档 §6「不做」冲突，2026-11-27 用户确认）

- 收件箱与未读分诊（§6：收件箱）
- 全局命令面板 `⌘K` 与看板/列表键盘流（§6：快捷键）
- 发送评论前的 @ 触发对象预览条（§6：发送评论前预览会触发谁）
- 智能体向导中的「权限」步骤（§2 / §6：不做权限档位与智能体访问权限）

---

## 执行与验证策略

- **分支与提交**：`plan-5-ux-workbench-polish` 分支，约定式提交，一次只做一件事，不 push。
- **质量门槛**：每个任务跑对应范围单测（Go `-race`、Vitest）、`pnpm typecheck`、`pnpm lint`；涉及前端的阶段加 `pnpm build`；合并前跑 `env -u NO_COLOR BATON_E2E_SERVER_PORT=28080 make check`（含 Playwright 全量 E2E，使用假 Pi，不动用户正在运行的开发环境）。
- **实机走查**：默认使用假 Pi 或 e2e 环境；用真实 Pi 或重启用户开发环境前先征得同意。
