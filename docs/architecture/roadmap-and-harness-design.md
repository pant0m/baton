# Baton（接力）产品北极星、演进路线图与 Harness / 插件架构设计

> 编写日期：2026-11-30｜基准版本：`v0.6.0` → 目标演进：`v0.7.0` ~ `v1.0.0`
> 调研基准：`multica-ai/multica@main`（`v0.13.0`）、DeepSeek Harness (`dsh`) / Stripe Minions / LangChain Harness Engineering、Anthropic Claude Code（Skills / MCP / Hooks / `.claude-plugin`）。

---

## 1. 北极星定位：Baton 究竟要做一个什么样的产品？

> **一句话定位**：
> **Baton（接力）是面向工程团队的「可审计多引擎人机接力交付操作系统」（The Auditable Multi-Engine Engineering Relay OS）。**

我们明确**不做“中文版 Multica”或“黑盒云端 Devin”**，而是围绕 Baton 已形成的差异化资产构建三条不可替代的护城河：

1. **BYO 异构引擎与零密钥托管**：原生支持 14+ 编码 CLI（Claude Code、Codex、Antigravity、Cursor CLI、Grok、OpenCode、Pi、Gemini、Qwen、Copilot、Cline、Amp、Kiro、PraisonAI/本地 Ollama），服务端不托管大模型密钥，直接复用团队现有订阅与内网算力。
2. **接力优先（Relay-First）与确定性工程门禁**：多态负责人（成员 / 智能体 / 4 模式小队）+ DAG 依赖自动唤醒 + 容器/Worktree 真实隔离 + **本地 `PreComplete` 确定性验证门禁与有界修复循环** + 冻结快照式人工验收 + 全链路脱敏回执与离线回放。
3. **无摩擦全场景指挥面**：Electron 零命令行内置守护进程 + 双向 `baton mcp serve` + 微信 iLink 扫码直连与 Webhook/IM 通知闭环。

---

## 2. 多版本产品路线图（`v0.7` → `v1.0`）

| 版本 | 战略主题 | 核心里程碑 |
| --- | --- | --- |
| **`v0.7.0`**（本轮交付） | **Agent Harness 底座 + P0 协作闭环 + 多角色零摩擦** | ① **Agent Harness 与 Claude MCP/Skills 融合**：Content-addressed 缓存友好技能投放（保留原名与 Level-1 渐进披露）、Claude 原生 `--plugin-dir` + `ENABLE_TOOL_SEARCH=auto:10%`、自动注入 `baton mcp serve` + MCP Resources/Prompts + `sse` 传输、本地 `PreComplete` 验证门禁（容器内执行 + `<=2` 轮有界修复）与同文件反复编辑死循环检测；<br>② **Baton 插件系统（`.claude-plugin/plugin.json` 兼容）**：打包 skills/MCP/hooks/agents + 4 套官方内置 Harness 插件模板一键安装；<br>③ **全端统一收件箱（Inbox）**：Cron-free Snooze 稍后提醒 + WebSocket 实时未读角标；<br>④ **真实 VCS PR 联动闭环**：GitHub/GitLab/Gitea 统一 PR 表、入站 Webhook 签名校验、Issue 侧边栏 PR 卡片、`Co-authored-by` 真实写入、PR 合并自动流转状态；<br>⑤ **Autopilots 自动化引擎 & 快捷操作（Quick Actions）**：Cron 定时巡检 + 入站 Webhook 条件触发、1-Click 快捷指令栏；<br>⑥ **4 类角色 12 项 P0/P1 体验与权限缺陷修复**。 |
| **`v0.8.0`** | **可视化小队指挥与内联代码评审** | 小队子任务实时 DAG 泳道、验收门禁内联 Git Diff 与行级退回批注、异构主/备引擎故障降级路由、对话多轮结论一键摘要建单。 |
| **`v0.9.0`** | **团队 Playbook、工程记忆与 IM 全闭环** | 场景化 Playbook 模板库、验收退回一键沉淀为项目级工程记忆、微信/飞书原生审批卡片（直接在手机端放行/退回）、项目/小队维度硬预算熔断与研发效能看板。 |
| **`v1.0.0`** | **企业级多机执行池与开放生态** | 标签化弹性执行池（按 `docker-linux`/`gpu-ollama` 调度漂移）、项目级细粒度 RBAC + 访客角色、不可变合规审计包、中英双语国际化与外部插件市场。 |

---

## 3. 深度技术调研结论与收敛选型

### 3.1 Multica 插件系统（V2）对标与取舍
- **Multica 演进教训**：Multica 推翻了 V1（14 张表 + 远程脚本），V2 放弃服务端 JS VM/WASM 沙箱，采用**不可变 ZIP 包 + 声明式配置 Schema + 只写密文表 + 外部 HTTP/MCP Hook + 独立无 Cookie 域双层 iframe 面板**。
- **Baton 选型**：
  - **吸收**：零服务端不可信代码执行、不可变/自包含插件包、人类独占安装权限（阻止 prompt-injected 智能体越权装插件）、统一声明式配置与失败降级（插件异常绝不拖垮主运行）。
  - **简化与超越**：对齐 **Anthropic `.claude-plugin/plugin.json` 开放标准**（同时兼容 Claude Code 生态），避免引入沉重的独立无 Cookie 域名双层 iframe 基础设施；v1 聚焦高价值的 **Skills + MCP + Harness Hooks + Agents 组合包**，单表族（`plugins` / `plugin_files` / `agent_plugins`）落在锁序第 12 级，与现有 `skills`/`mcp_servers` 零命名冲突、零外键、单事务原子清理。

### 3.2 DeepSeek Harness & 现代 Agent Harness 工程化启示
- **核心公式**：`Agent = Model + Harness`。前沿模型趋同时，工程可靠性由 Harness 决定。
- **Baton 已定位并修复的 6 个根因缺口**：
  1. **Prefix Cache 失效与渐进披露缺失**：旧版 `daemon/skills.go` 给每个技能注入随机前缀 `baton-<hex>-<i>-<slug>`，导致每次运行/续跑都击穿 LLM Prefix Cache 且破坏 `/skill` 引用；改用内容哈希确定性路径并保留原 `name`，在 Claude 启用 `--plugin-dir`，在其他引擎注入按字母排序的 `<available_skills>` Level-1 目录。
  2. **缺少本地 `PreComplete` 确定性验证门禁**：在 `daemon/harness.go` 中将 `checkDelivery` 升级为 5 阶段 Harness 流水线（`PreRun → Execute → PreComplete → PostRun → OnFailure`），验证命令在**同一隔离边界**（`docker_worktree` 时在容器内且不注入 `BATON_RUN_TOKEN`）执行，失败后最多有界修复 2 轮，阻止坏代码进入 PR 或人工审核。
  3. **同文件高频改写盲区**：`DoomLoopDetector` v2 在精确重复之外新增同文件连续修改次数与连续工具失败计数熔断。
  4. **MCP 能力断层与上下文膨胀**：自动注入内置 `baton mcp serve`（让非 Pi 引擎同样具备 `baton_*` 工具）、默认对 Claude 开启 `ENABLE_TOOL_SEARCH=auto:10%` 延迟加载 MCP Schema、补齐 `sse` 传输、修复 `grok` 适配器漏接 MCP 密钥脱敏，并在 `baton mcp serve` 实现 `resources` 与 `prompts`。

### 3.3 Multica P0 模块的“去债”重构选型
- **Inbox**：吸收 Multica 极简无 Cron 的 `returned_at = snoozed_until` + `GREATEST(created_at, returned_at)` 排序机制；改进为 `read_at`/`archived_at` 时间戳列，便于审计和清理。
- **VCS PR**：避免 Multica 的 `github_pull_request` + `vcs_pull_request` 双套表历史包袱，从第一天采用**单一统一表 `issue_pull_requests`** 按 `provider`（`github`/`gitlab`/`gitea`）兼容全平台，并彻底接通 `code_settings` 的 4 项开关。
- **Quick Actions**：在保留“安全评论派发”的同时支持可选原子状态流转（`target_status_key`），满足研发团队高频一键宏诉求。
- **Autopilots**：采用 `CatchUpLatestOnly` 防雪崩策略、服务端 `/cron-preview` 统一解析器、Webhook 入站条件过滤与历史可回溯记录。

---

## 4. `v0.7.0` 数据与锁序契约（遵守 `AGENTS.md`）

- 迁移文件：`server/migrations/045_v070_harness_plugins_inbox_vcs_autopilots_quick_actions.up.sql`（及 `.down.sql`），严格 **0 外键、0 级联**，所有表均含 `workspace_id`。
- 锁序兼容性（`internal/testutil/lockorder.go`）：
  - `project_resources.verification_policy` 归属既有 `projects` 级（Rank 4）；
  - `issue_pull_requests` 在 `issues` 之后加锁；
  - `plugins` / `agent_plugins` 归属 Rank 12（与 `skills` / `mcp_servers` 并列）；
  - `inbox_items`、`quick_actions`、`autopilots` / `autopilot_runs` 在独立路径或后置写入，不破坏既有 14 级严格单调锁序。
