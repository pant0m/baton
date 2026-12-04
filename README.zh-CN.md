# 接力（Baton）

[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![CI](https://github.com/pant0m/baton/actions/workflows/ci.yml/badge.svg)](https://github.com/pant0m/baton/actions)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](server/go.mod)
[![Node >=22](https://img.shields.io/badge/Node-%3E%3D22-339933?logo=node.js&logoColor=white)](package.json)

[English](README.md) | 简体中文

接力（Baton）是一个让人和编码智能体在结构化工作流中协作、交接任务的平台。在网页或桌面客户端中登录并创建工作区后，可以用看板、列表、自定义工作流和人工验收门禁管理任务，通过 `baton mcp` 在常用 IDE 中直接读写工作区，也可以接入任意多台运行本地编码 CLI（Pi、Claude Code、Codex、Grok 以及支持本地 `Ollama` / `vLLM` / `LM Studio` 离线模型的 `PraisonAI`）的机器，结合 4 种智能体小队模式、Git Worktree / Docker 容器沙箱隔离以及 Baton Ship 自动 Draft PR 与 CI 修复流水线协同交付——所有模型订阅、本地模型服务与 API 凭据始终保留在你自己的机器上。

每个新工作区都有一位默认名为「接力官」的总控。把需求告诉它，它可以直接回答，也可以建任务、指派给合适的智能体或小队，并告诉你去哪看进展。管理员可在智能体详情页查看内置角色说明，追加在对话和任务中都生效的工作区备注。

可以请接力官从对话里交办任务、安排唤醒并查验交付。需要新建智能体或小队时，它会先展示职责、运行时、完整指令和接下来的步骤，等管理员确认。执行中有补充需求时，它可以更新任务描述，并把补充发给智能体当前的运行或排入下一轮。需要人工验收时，指定审核人可以在同一对话查看本轮交付和附件、通过并交接，或填写理由后退回。接力官跟进决定并汇报任务的实际状态。智能体补交后再次送审会创建新轮次，旧交付保留在验收历史中。

在任务侧栏添加唤醒，也可使用 `baton wakeup schedule` 或 MCP 的 `baton_wakeup_schedule`。CLI 可用 `--wait-for review-decided` 等待通过、退回或取消验收。规则还可等待成员回复、状态或负责人变更、标签添加、任务上的运行结束、全部子任务完成，以及关联 PR 合并、关闭或检查结束。定期检查可以按固定间隔或每天指定时间触发，并需设置结束时间。

在同一对话用相同条件重新安排唤醒，会更新待触发规则的指示和到期时间。用 `--summary` 或 MCP 的 `summary` 添加一行说明，最多 160 字。对话显示「等待汇报」或「已汇报」及相对到期时间，悬停可查看准确时间。

事件规则默认只触发一次。重复规则默认最多触发 20 次，可设置为 1–200 次。条件默认等待 24 小时，最长 7 天，到期可唤醒智能体或结束规则。一次性定时唤醒最远可排到 30 天后。展开任务规则可立即唤醒、编辑指令或删除规则。取消或删除会撤回规则已发起且还在排队的运行。失败的唤醒可以重试，归档对话会取消其中待触发的唤醒。

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/baton-architecture-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/baton-architecture-light.svg">
    <img alt="Baton 系统架构图" src=".github/assets/baton-architecture-light.svg" width="100%">
  </picture>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/baton-workflow-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/baton-workflow-light.svg">
    <img alt="Baton 人机工作流交接流水线" src=".github/assets/baton-workflow-light.svg" width="100%">
  </picture>
</p>

## 环境要求

- Docker 和 Docker Compose
- Go 1.27
- Node.js 22
- pnpm 10

## 本地启动

```sh
pnpm install
cp .env.example .env
openssl rand -hex 32
```

将生成的密钥填入 `.env` 的 `BATON_JWT_SECRET`，然后运行 `make up`。打开命令输出中 `Web` 一行的网址，默认是 `http://127.0.0.1:3000`。输入任意有效格式的邮箱，用页面显示的固定验证码 `888888` 登录，然后创建工作区。

如果服务端的 `8080` 或网页的 `3000` 已被占用，分别在 `.env` 中设置 `BATON_PORT` 和 `BATON_WEB_PORT`。改动网页端口后，将 `BATON_APP_URL` 也设为对应的网址，例如 `http://127.0.0.1:3001`。

请使用 `BATON_APP_URL` 中的主机名访问网页。开发模式下，WebSocket 的来源检查允许在相同协议和端口下互换 `localhost` 和 `127.0.0.1`。这两个主机名各自保存登录 Cookie。

运行 `make status` 可查看本地服务状态。用完后运行 `make down` 停止本次开发环境启动的进程。

开发模式下，React StrictMode 会挂载工作区布局两次，并关闭第一次挂载中尚在连接的实时 WebSocket。因此，每次重新加载页面时，浏览器控制台可能出现一次 “WebSocket is closed before the connection is established”，实时连接仍会正常建立。

在 `.env` 中设置 `BATON_DEV_VERIFICATION_CODE` 才会启用固定验证码（仅限 `BATON_ENV=development` 开发模式）。示例配置已将它设为 `888888`；启用后任何能打开登录页面的人都能以任意邮箱身份登录，因此 `BATON_HOST` 和 `BATON_APP_URL` 必须使用回环主机名（`127.0.0.1` / `localhost`）。删除该设置后，开发模式会生成随机验证码并写入服务端日志。

## 生产环境一键部署（Docker Compose）

面向团队内网或公网生产环境，仓库内置多阶段 `Dockerfile` 与 `deploy/` 一键生产编排栈（包含 `PostgreSQL 17`、`baton-migrate` 自动数据库迁移、内置 6 大平台 CLI 二进制分发包的 `baton-server`、`Next.js` 前端服务，以及支持零配置自动签发 HTTPS 证书或内网 HTTP 监听的 `Caddy 2` 反向代理）：

```sh
cp deploy/.env.prod.example deploy/.env.prod
# 编辑 deploy/.env.prod：
#   1. 修改 POSTGRES_PASSWORD，并同步更新 BATON_DATABASE_URL 中的数据库密码
#   2. 用 openssl rand -hex 32 生成至少 32 字节密钥填入 BATON_JWT_SECRET
#   3. 公网自动 HTTPS 填写 BATON_DOMAIN=baton.example.com 与 BATON_APP_URL=https://baton.example.com
#      内网 HTTP 保持 BATON_DOMAIN=:80，并将 BATON_APP_URL 设为实际访问地址（如 http://192.168.1.50）
#   4. 按需配置 SMTP / Resend 验证码邮件网关，以及 GitHub OAuth 或通用 OIDC（Okta / Keycloak / Google Workspace / Entra ID）单点登录

docker compose -f deploy/docker-compose.prod.yml up -d
```

- **统一反代与双通道 WebSocket**：Caddy 将 `/api/*`（含浏览器实时通道 `/api/realtime`、执行端通道 `/api/daemon/ws`、CLI 一键安装 `/api/cli/*` 及入站 Webhook）与 `/health` 直接转发至 `server:8080`，其余页面请求转发至 `web:3000`。
- **团队认证、设备会话管理与通知集成**：生产环境支持 **SMTP / Resend** 邮件验证码投递、**GitHub OAuth** 与 **通用 OIDC** 单点登录，以及**服务端可撤销设备会话（`user_sessions`）**——用户可查看活跃登录设备（IP、User-Agent、最近活跃时间）并一键注销单台或全部设备（实时断开对应 WebSocket 连接）。工作区同时支持配置 **Slack、飞书（Feishu）、Telegram 与 HMAC-SHA256 签名 Webhook** 通知，并支持通过签名入站 Webhook 直接执行人工验收门禁的通过/退回操作。

## 多平台安装与构建

`baton` 将命令行工具与执行端守护进程集成为单一静态可执行文件，原生支持 6 大主流操作系统与处理器架构：

| 平台 | 架构目标 | 说明 |
| --- | --- | --- |
| macOS (Apple Silicon) | `darwin/arm64` | M 系列芯片 Mac |
| macOS (Intel) | `darwin/amd64` | Intel 芯片 Mac |
| Linux (x64) | `linux/amd64` | 64 位 x86 Linux 服务器与工作站 |
| Linux (ARM64) | `linux/arm64` | ARM64 Linux 服务器、云主机与开发板 |
| Windows (x64) | `windows/amd64` | 64 位 x86 Windows 10/11 与 Server |
| Windows (ARM64) | `windows/arm64` | ARM64 Windows 设备 |

### 1. 从已部署的 Baton 服务端一键安装

服务端内置跨平台安装脚本与二进制托管接口（`/api/cli/version` 与 `/api/cli/binary`，附带 `X-Baton-Version` 和 `X-Baton-SHA256` 校验头；Next.js 的 `/api/*` 代理同样转发）：

- **macOS / Linux（POSIX Shell）**：
  ```sh
  curl -fsSL <地址>/api/cli/install.sh | sh
  ```
- **Windows（PowerShell）**：
  ```powershell
  irm <地址>/api/cli/install.ps1 | iex
  ```

### 2. 从 GitHub Releases 下载预编译包

可直接前往 [GitHub Releases (`pant0m/baton`)](https://github.com/pant0m/baton/releases) 下载对应平台（macOS Apple Silicon/Intel、Linux x64/ARM64、Windows x64/ARM64）的预编译压缩包及 `SHA256SUMS` 校验清单，解压后将 `baton`（或 `baton.exe`）放入系统 `PATH`。

### 3. 本地构建与全平台交叉编译

```sh
make cli            # 构建当前平台的 ./server/bin/baton
make cli-dist       # 交叉编译全部 6 个平台的 CLI 分发包（供服务端 /api/cli/* 托管）
make desktop-build  # 构建 Electron 桌面客户端渲染层与主进程
make desktop-dist   # 交叉编译内置 sidecar 并打包当前平台桌面安装器（.dmg / .exe / .AppImage）
make release-dist   # 构建全平台发布归档压缩包与 SHA-256 校验清单
```

### 4. Electron 桌面客户端（`apps/desktop`）

Baton 提供跨平台原生桌面客户端（macOS、Windows、Linux），完整复用 `@baton/views` 界面并内置零命令行执行端守护能力：

- **内置 `baton daemon` 零命令行接入**：在桌面端登录并进入工作区后，主进程会自动通过会话签发专属桌面访问令牌（由系统密钥链 `safeStorage` 加密存储），自动继承 macOS / Linux 登录 Shell 的 `PATH`（无需从终端启动也能探测本机 `pi`、`claude`、`codex`、`grok`、`git`、`node`），并在后台自动拉起与守护内置 `baton daemon` 进程（含 200 行脱敏日志环形缓冲、工作区切换自动重连与异常指数退避重启）。
- **本机回环桥接与多服务端切换**：内置 `127.0.0.1` 随机端口桥接服务，反向代理 `/api/*`、`/health` 与 `/api/realtime` WebSocket，自动适配本地开发服务端与远端 HTTPS 生产服务端，可在「设置 → 桌面客户端」随时动态切换服务端地址并清空旧缓存。
- **系统托盘与全局快捷键**：提供托盘菜单（打开窗口、查看内置守护进程状态、检查更新、跳转设置、退出应用）及 `Alt+Space` 全局显隐快捷键；开启内置守护进程时关闭主窗口会自动最小化常驻托盘。
- **系统原生通知**：当后台任务运行或私密对话回复结束（完成 / 失败），或任务进入人工验收门禁（「待我审核」）时自动弹出操作系统原生通知，点击通知即可聚焦桌面窗口并直接跳转到对应任务或对话页面；可在「设置 → 桌面客户端」中开关「启用系统原生通知」并点击「发送测试通知」验证系统通知权限。
- **应用内自动更新（`electron-updater`）**：在「设置 → 桌面客户端」中可开关自动更新、开机自启、机器名称、授权浏览根目录与最大并发数，并支持从 GitHub Releases（`pant0m/baton`）检查新版本、实时查看下载进度与一键重启完成升级。

> **macOS 打开提示「Apple 无法验证 “Baton” 是否包含恶意软件」说明**
> 开源社区预编译版默认采用本地 Ad-hoc 签名（未附带付费 Apple Developer ID 公证票据），通过浏览器下载 `.dmg` 拖入「应用程序」后会被 macOS Gatekeeper 加上隔离标记。任选以下一种方式即可正常打开：
> 1. **终端一键安装（自动跳过浏览器隔离标记并启动，推荐）**：
>    ```sh
>    curl -fsSL https://raw.githubusercontent.com/pant0m/baton/main/scripts/install-desktop-macos.sh | bash
>    ```
> 2. **已拖入「应用程序」后，终端执行一行放行**：
>    ```sh
>    xattr -cr /Applications/Baton.app
>    ```
> 3. **系统设置放行**：打开「系统设置 → 隐私与安全性」，拉到底部点击「仍要打开（Open Anyway）」。

## 自动更新（CLI、执行端与服务端）

### 1. 命令行手动更新（`baton update`）

`baton update` 支持从当前连接的 Baton 服务端或 GitHub Releases（`pant0m/baton`）获取最新版本，自动校验 SHA-256 摘要并原子替换当前可执行文件（Windows 下会自动将运行中的旧文件重命名为 `.old` 后完成替换）：

```sh
baton update                           # 自动选择更新源（优先已连接服务端，回退 GitHub Releases）
baton update --check                   # 仅检查是否有新版本，不执行下载替换
baton update --source server           # 强制从当前配置的 Baton 服务端更新（版本严格对齐服务端）
baton update --source github           # 强制从 GitHub Releases (pant0m/baton) 更新
baton update --force --restart-daemon  # 强制重装并在替换完成后重启后台执行端
```

### 2. 执行端后台自动更新（在途排空平滑重启）

`baton daemon` 默认开启后台自动更新检查（`auto_update=true`）：
- **持久化开关**：可通过 `baton config set auto_update true` 或 `baton config set auto_update false` 修改本机默认行为。
- **单次启动覆盖**：可通过 `baton daemon start --auto-update=false` 或环境变量 `BATON_AUTO_UPDATE=0` 在当前进程禁用自动更新。
- **无损排空保证**：后台检测到新版本并完成 SHA-256 校验与落盘后，执行端会立即**停止认领新任务**，但绝不中断正在执行的子进程；待本机所有在途运行自然执行完毕归零后，自动平滑重启切换至新版本（macOS / Linux 通过 `exec` 原地替换进程镜像并保持原 PID 不变，Windows 自动拉起新版后台守护进程）。

### 3. 自托管服务端一键更新（`make update`）

自托管 Baton 服务端可通过以下命令检查并完成全栈升级：

```sh
node scripts/self-update.mjs --check   # 仅检查远端仓库是否有可用更新
make update                            # 拉取最新代码、执行数据库迁移、重新构建多平台 CLI 与前端并重启本地服务
```

## 工作区里的任务

- 创建工作区页面展示四步协作路线图与当前登录账号（可随时切换账号退出登录），表单会预览第一个任务的编号（如 `ACM-1`）。默认勾选「创建入门任务」，建好工作区后会在看板上按阅读顺序新建三条简短任务：连接机器、创建智能体、给智能体指派任务。进入工作区看板后，顶部会自动展开交互式「快速上手」三步引导卡片（1. 连接执行电脑 → 2. 创建智能体 → 3. 指派首个任务），支持在卡片内直接复制连接命令、实时感知运行时上线、原地弹窗创建或一句话生成智能体，并在确认后指派首个任务；引导可随时收起或跳过，隐藏后仍可从侧栏底部的「快速上手」或命令面板重新打开。
- 工作区侧栏顶部名称旁提供工作区切换与「新建工作区」菜单；主导航收敛为「任务」「项目」「文档库」「对话」「团队」五项，底部是「运营看板」与「设置」。「任务」承载未读通知与待审核合计徽标，进入后通过顶部水平二级栏切换「全部任务」「我的任务」「收件箱」（内含「待我审核」页签，独立路由 `/<网址名>/reviews` 与快捷键 `G R`、`G N`、`G M` 保留）、「运行中」「已订阅」、已固定的自定义视图及「全部视图」；「无项目」随「项目」展开。图标标识各项入口，并突出显示当前栏目。窄屏上可从顶部栏打开导航抽屉，进入其他页面后抽屉会关闭。桌面侧栏可折叠成图标栏，浏览器会记住折叠偏好。展开侧栏后可查看置顶。
- 私聊消息提供「建为任务」。在完整聊天或快捷抽屉中确认任务的标题、描述、项目和负责人。所选消息的附件会一起带入任务，来源消息旁会显示正式编号。提交中断后可以用同一份草稿重试。任务被删除后，消息会显示「重新建为任务」，点击后可重新编辑并获得新编号。
- 看板和任务列表支持完整编号查询。当前浏览器按成员、工作区和项目保存筛选。项目使用自定义工作流时，可在指定成员处理的步骤勾选「需要此成员人工验收」，填写步骤标准。进入验收步骤时，看板拖动、状态下拉和任务详情都支持选择一条交付评论或填写摘要。命令行使用 `baton issue status <编号> <审核步骤> --review-summary <摘要>` 或 `--review-comment <评论 UUID>`。智能体运行可发表署名评论并提交自己的成果。
- 指定成员从「待我审核」核对冻结的标准、交付正文和评论版本，再签署通过或退回。待办任务可以调整项目，同一工作流内移交项目会保留有效签署。已送审的任务须先处理当前轮次。已完成的任务移入带验收步骤的项目时，需要该工作流的有效签署，否则会被拒绝；可以先恢复为待办再移入送审。换项目后任务正好落在验收步骤时，页面会请你选择本轮交付评论或填写摘要。改派审核人时可选本轮提交人以外的工作区成员。历史运行详情会标明当时是否有可核实的署名记录。
- 侧栏顶部有「搜索」和「快捷新建任务」两个入口，在任意页面都能直接新建任务。按 `⌘K`（macOS）或 `Ctrl+K` 打开命令面板：可执行新建任务和切换外观，跳转到各个页面和设置分区，按任务标题或完整编号搜索任务，并按名称或描述查找项目、智能体、小队和技能。用 `↑` `↓` 选择，回车打开，`Esc` 关闭。
- 「设置」以弹窗打开，盖在当前页面上，不离开正在看的页面；默认进入「常规」，宽屏左侧支持按名称或关键词快速搜索，并按「常用设置」（「常规」「个人资料」「外观」「通知」与工作区核心项「成员与邀请」「工作流」「状态库」「代码」「MCP 服务」「用量分析」）及默认折叠的「高级与自动化」（「标签」「任务类型」「插件」「快捷操作」「自动化」「消息推送与审批网关」「API 令牌」「安全与加密」，桌面端另含「桌面客户端」）渐进展示；窄屏铺满屏幕并改为顶部标签。「常规」显示网址名、任务前缀和你的角色，工作区所有者和管理员可以修改工作区名称（`PATCH /api/workspace`）。「个人资料」修改你在所有工作区显示的名称（`PATCH /api/me`），并列出你加入的工作区。「外观」提供「浅色」「深色」和「跟随系统」三种主题，偏好保存在当前浏览器，刷新页面时直接以所选主题显示，不会闪烁。点右上角关闭按钮或按 `Esc` 回到原页面，从命令面板或直达 `/<网址名>/settings/...` 进入高级分区时会自动展开对应分组并聚焦当前项，关闭后进入任务看板。
- 网页端和桌面端支持简体中文和英语。首选浏览器或系统语言以 `en` 开头时，首次使用以英语显示，其余使用简体中文。在「设置 → 个人资料 → 界面语言」切换后立即生效，网页端和桌面端共用同一账号偏好。
- 在对话或任务评论中，从 `@` 候选中选中的提及会高亮显示。任务侧栏的「责任人」是对结果负责的工作区成员，指定后会自动订阅任务。「负责人」是执行任务的成员、智能体或小队。
- 指派会触发运行时，可选「指派并开始」「指派但先不开始」或「取消」。「指派但先不开始」会在同一次更新中保存负责人并将任务移到待规划。新建任务时，选择智能体或小队后，表单会提示创建后是否触发运行，以及待规划、关闭或等待前置任务等原因。
- 任务负责人选项、评论的 `@` 候选和新建私密对话列表会显示智能体的离线状态、排队数和执行中数量。只有对话所有者的计数包含该私密对话。任务评论框旁显示被指派智能体或小队的当前运行。前置任务、运行时离线或并发限制导致的等待会在运行状态附近说明，等本地工作目录时会显示正在占用它的任务编号（若占用者是公开任务）。
- 任务侧栏的「执行用量」汇总全部任务运行，包括自动重试和小队成员，并可展开按智能体查看。汇总显示输入、输出、缓存读取、缓存写入、合计 Token 和 CLI 上报的费用。有运行未报费用时会标明缺少的运行次数，全部未报时显示「未知」。「执行日志」按时间倒序显示各次运行的触发来源、状态、用时或上报费用，表头显示累计费用，可打开最新一次运行的完整日志。私密对话用量只在「我的私密对话」统计中可见。
- 「设置」里的「用量分析」汇总智能体运行的次数、Token 消耗和 CLI 上报的费用，按日显示趋势，并按模型和智能体列出明细。时间范围可选「近 7 天」「近 30 天」（默认）或「全部」。统计范围默认是「任务运行」，即工作区内所有任务的运行；切到「我的私密对话」只统计你本人发起的私密对话，其他成员的对话不会计入任何人的统计。部分用量记录没有上报费用时，费用会标为部分值。
- 「用量分析」页顶部的「工作区额度预算」可以按「近 7 天」或「近 30 天」设置 Token 上限和费用上限（USD），留空表示不限，并用进度条显示已用比例：达到 80% 标为「接近上限」，达到或超过上限标为「已超额」。预算只统计任务运行，不计入任何人的私密对话，也不会自动暂停运行。所有成员都能查看，只有工作区所有者和管理员可以设置或清空（`GET`/`PUT /api/usage/budget`）。
- 在「项目」中新建项目、关联 Git 仓库并指定分支或提交，也可以添加执行端机器上的本地目录（见下文「本地目录与并行隔离」）。项目页以该项目的看板为主体，进度、属性和仓库放在右侧的「项目详情」栏，可以收起，收起状态只在本次浏览该页时保留；窄屏时详情栏排在看板下方。
- 只有工作区所有者和管理员可以在「状态库」中新增状态或调整分类内的顺序，也可以在「工作流」中选择步骤和设定交接成员。普通成员可以查看状态库和工作流。新建项目时预选工作区当时的默认工作流，保存后绑定所选工作流；通过接口新建项目且未指定工作流时，绑定当时的默认工作流。后来更改工作区默认工作流时，已有项目继续使用各自绑定的工作流。切换项目工作流时，如果原有任务所在的状态在新流程中缺失，页面会要求选择迁移目标。
- 「任务」提供看板、泳道、列表、表格与甘特图。工具栏统一收口为「视图」「显示」（含布局、分组排序与列显示）及可搜索的「筛选」面板与搜索框，已生效的筛选条件以可一键移除的标签展示，任务页和项目页共用，窄屏时自动换行。在看板上可拖动任务调整顺序和状态，也可以用卡片的移动菜单。移动会交接给其他成员时，页面会先请你确认。把当前智能体或小队负责的任务移出待规划时，可以选「移动并开始」或「暂不开始」，也可以关闭确认框取消这次移动。批量移动会显示受影响的指派数。暂缓后任务保留负责人和新状态，成员可在任务页点「开始」，也可发送一条会启动运行的评论。前置任务完成后，只会自动启动已经获准运行的任务。
- 工具栏的「视图」菜单把任务页或项目页当前的筛选、看板或列表布局和显示列存成命名视图。菜单列出「我的视图」和「共享给工作区的视图」。选中视图后，页面标题与工具栏同步显示视图名（可一键「返回全部任务」），当前浏览器为这一页记住的筛选、布局和显示列换成视图的内容，其他项目页记住的筛选不变。之后再改筛选，视图名后会标出「已修改」：所有者可以「更新视图」，其他成员可以「另存为我的视图」，不更新就不会改动已保存的视图。所有者还可以重命名、共享给工作区、固定到任务顶部标签栏、复制链接和删除视图，并可从菜单直达「管理所有视图…」。链接形如 `/<网址名>/issues?view=<id>`，项目页是 `/<网址名>/projects/<项目>?view=<id>`。视图只保存条件，不保存结果：打开链接的成员看到的是自己按这些条件查到的任务。视图默认只有自己可见，打开不存在或未共享的视图链接时，页面提示「视图不存在或未共享」并保留原有筛选。任务页的视图和各项目页的视图互不出现在对方的菜单里。同一个人在同一页的视图名不区分大小写唯一，名称最多 60 个字符，每人在每个工作区最多保存 50 个视图。视图引用的项目、负责人、标签或状态被删除后，打开时会忽略这些条件并给出提示。删除项目会一并删除它的项目页视图。接口是 `GET`/`POST /api/issue-views`（用 `project_id` 选择项目页）和 `GET`/`PATCH`/`DELETE /api/issue-views/{id}`。
- 「设置 → 标签」管理工作区标签：每个标签有名称（工作区内不区分大小写唯一）、`#RRGGBB` 颜色和可选描述。所有成员都能查看和给任务打标签，只有工作区所有者和管理员可以新建、编辑或删除标签。新建任务和任务详情侧栏都能选择标签，看板卡片、列表和「我的任务」以彩色标签显示。删除标签会把它从所有任务上移除。接口是 `GET`/`POST /api/labels` 和 `PATCH`/`DELETE /api/labels/{id}`，任务通过 `label_ids` 设置标签，列表用 `label_id` 筛选。
- 「我的任务」（`/{slug}/my-issues`）是个人工作台，按最近更新排序，分为「指派给我」「进行中」（指派给你且状态属于进行中分类）和「我创建的」三组，每组最多显示最近的 100 个任务。
- 任务详情依次显示标题、Markdown 描述、子任务和动态。动态标题旁可订阅通知。待验收时，动态顶部显示「交付与验收」，并提示指定验收人「待你验收」。已处理轮次可从「验收历史」或对应的动态记录打开。评论支持回复、用 `@` 提及成员和添加附件。窗口足够高时评论框固定在动态底部，可用「跳到底部」回到最新动态。
- 任务属性在宽屏显示于右栏。窄屏可从页头的「任务属性」跳到属性栏。点属性值可搜索并选择状态、负责人、责任人等选项。未设置的优先级、任务类型、项目、标签和日期可从「添加属性」设置。唤醒和执行日志始终可见，Token 和费用汇总在执行日志的「用量」内。协作召唤、接力泳道和交付物版本可在动态下方展开。浏览器按成员和工作区记住各区的展开状态。
- 通过「添加关系」设置父任务、前置、受阻任务、重复单或 PR。已有关系显示在侧栏。也可以在新建任务时填写前置编号。看板、列表和「我的任务」会显示「等待 N 项」。等待期间，指派或工作流交接触发的运行会暂缓，显式 @ 和运行追加输入照常处理。前置任务全部完成或解除后，符合条件的任务会启动一次「前置完成」运行。前置已取消时仍会等待，可在侧栏解除该依赖。
- 在任务页点击「置顶」，可从侧栏快速回到该任务。可以在侧栏调整置顶顺序或取消置顶。

附件保存在 `BATON_STORAGE_DIR` 指定的目录，默认是服务端启动目录下的 `./data/storage`。请将该目录与 PostgreSQL 数据库一起备份。单个附件的大小上限默认为 25 MiB，可通过 `BATON_MAX_UPLOAD_MB` 设为 1 到 1024 MiB。服务端检测到上传请求体读取中断时，将错误归为文件字段的 `400 validation`。

通过 `PATCH /api/issues/{issue}` 替换描述附件时，需在 `description_attachment_ids` 之外提交当前 `revision`。版本已过期时，接口返回 `409 stale_revision`。附件集合、标题或描述有实际改动时，同一次请求只增加一次版本号。未绑定的上传文件和评论附件只允许上传者或工作区所有者、管理员删除。工作区成员可以通过编辑描述附件集合或直接调用 `DELETE /api/attachments/{id}` 删除描述附件。两种方式都会增加任务版本号，并记录操作者的 `description_changed` 动态，即使描述文字没有改动。

工作区成员可用 `POST /api/issues/{issue}/comments/preview` 预览评论路由。请求包含 `body`，空字符串可查询默认接收者，回复时可带 `reply_to_id`。返回的 `recipients` 列出接收者及其 `start`、`busy` 或 `skipped` 结果和原因。该接口以只读方式计算路由，仅接受工作区成员凭据。

看板和任务页通过 WebSocket 接收工作区变更，断线重连后会重新查询数据。实时通道每 30 秒检查一次是否需要发送心跳，发送队列中有待发送消息时会跳过应用心跳。退出登录或撤销访问令牌时，服务端会关闭该用户在所有工作区的实时连接，仍有有效凭证的客户端可以重连。

页面默认连接自身来源下的 `/api/realtime`。如果前置代理不转发 WebSocket 升级请求，可以在构建网页时设置 `NEXT_PUBLIC_BATON_REALTIME_URL`，指定绝对 `ws://` 或 `wss://` 地址。覆盖地址必须与网页使用同一个主机名，因为登录 Cookie 绑定在主机名上。地址可以使用不同的端口或路径。`BATON_ALLOWED_ORIGINS` 可用逗号分隔列出额外允许连接 WebSocket 的网页来源，每项包括协议、主机和可选端口。服务启动时会将来源的协议和主机转为小写，并移除默认端口和末尾斜杠。`BATON_APP_URL` 和 `BATON_ALLOWED_ORIGINS` 中的国际化域名须使用 ASCII（Punycode）形式，IP 地址须使用浏览器发送的规范形式。

## 智能体与执行端

- 「智能体与小队」页用标签切换「智能体」和「小队」，标签上显示未归档的数量。在「智能体」中配置执行端、模型、指令、并发数、单次运行硬预算与死循环防护（`max_run_tokens` 单次 Token 上限、`max_run_cost_usd` 单次美元费用上限、默认开启的 `doom_loop_protection` 死循环自动纠偏）、技能与 MCP。当单次运行累计 Token 或费用超出设定硬上限时，执行端立即以 `run_budget_exceeded` 终止子进程；当检测到连续 4 次完全相同的工具调用（`A,A,A,A`）或连续 3 轮交替工具调用（`A,B,A,B,A,B`）时，执行端会向支持实时引导的引擎（Pi、Claude Code）自动注入一次纠偏提示，若死循环再次出现（或引擎不支持中途注入）则以 `run_doom_loop` 安全中止。新建智能体分三步：选择执行端（显示在线状态，也可以暂不绑定）、填写身份与指令及执行配置、完成。每一步校验通过才能前进，返回上一步时已填内容保留。创建完成后可以直接发起私密对话、指派任务或查看智能体；所选建议技能绑定失败时可以单独重试。编辑智能体仍是单页表单。
- 点击「一句话生成智能体」并选择在线执行端，左侧输入描述，右侧显示可直接修改的草案。之后的每条消息都会在右侧当前草案（包括你的手动修改）的基础上修改。点击「使用此草案」进入新建流程的第二步，执行端已预选。
- 工作区所有者和管理员可在未归档的智能体详情页发起私密对话或新建任务，弹窗会预选该智能体。详情页列出最近 10 次任务运行，可查看任务编号、触发来源和执行日志，并单独提示当前已认领或运行中的任务。顶部卡片显示智能体头像，头像角标表示所绑定运行时在线、离线或已归档；右侧属性栏显示绑定运行时的在线状态。
- 新建智能体时默认选中第一个在线执行端，编辑时保留原有绑定（包括未绑定）。「模型」可以直接输入模型 ID，也可以搜索在线执行端返回的模型列表（按提供方分组）。选择「使用运行时默认模型」时该项留空。列表会在服务端缓存，输入框旁的刷新按钮会让执行端立即重新获取。
- Claude Code 的模型列表由 Baton 人工维护，包含 `opus`、`sonnet`、`haiku` 别名和 Claude Opus 5.5、Sonnet 5.5、Haiku 5.5、Fable 5.2。已保存的 4.x 型号会保留，界面显示「不在列表中」。
- Codex 的模型列表由执行端通过 `codex debug models` 查询，按 CLI 报告的优先级显示可选模型。查询失败时仍可直接输入模型 ID。供应商状态通过 `codex login status` 判断登录情况，模型数来自同一模型查询，查询失败时显示为 0。
- 「技能」列表可以按名称或描述搜索；技能来自多种来源时，还可以按来源筛选。技能库支持四种添加方式。可以手动编写，从本地上传 `SKILL.md`、目录或 ZIP，从 GitHub 地址导入，或从在线执行端发现并复制。遇到同名技能时，可以停止、覆盖并保留原有绑定、另存或跳过。技能可能包含脚本，脚本以执行端的操作系统用户身份运行，没有沙箱隔离。请确认来源可信后再绑定启用。
- 在工作区「MCP 服务」中配置共享服务，再到智能体详情页分配。详情页也能配置仅此智能体使用的私有服务。出现同名服务时，优先使用智能体私有配置，其次是工作区共享配置，再次是本机 CLI 配置。已保存的密钥值不会回显，可以替换或清除。
- 「运行时」显示已注册机器的在线状态、CLI 版本、并发数和最近心跳，同一个工作区可以接入任意多台客户端机器，数量不限。支持本地目录并行隔离的执行端会标注「支持并行 Worktree」。离线运行时默认隐藏，勾选「显示离线运行时」可查看，页面会提示隐藏了几个。点「连接机器」可复制在这台电脑（单条 `baton setup`）或另一台机器（POSIX `curl -fsSL <地址>/api/cli/install.sh | sh` 或 Windows PowerShell `irm <地址>/api/cli/install.ps1 | iex` 安装命令行 + `baton setup --token`）上的一键接入命令，并可展开查看常用守护进程与开机自启命令；弹窗打开后有新的运行时上线，会提示连接成功。在项目中选择「添加本地目录」，可以通过在线执行端浏览目录并绑定项目资源。
- 供应商与订阅状态：「运行时」页右上角的「供应商状态」和「用量分析」页的「执行端供应商与订阅状态」卡片，会通过在线执行端实时检查每个模型供应商的凭据是否就绪，显示认证方式（OAuth 订阅、API 密钥或环境变量）、到期时间和可用模型数（`GET /api/runtimes/{id}/providers`，点「刷新状态」重新检测）。执行端收到 `providers.status` 请求后，Pi 运行时对每个供应商运行 `pi auth check --provider <名称> --json --no-refresh`，Claude Code 运行时运行 `claude auth status`（供应商 `anthropic`），Codex 运行时运行 `codex login status`（供应商 `openai`），Grok 运行时从 `grok models` 读取登录状态和模型列表（供应商 `xai`）。只回传就绪状态、认证方式、原因代码、到期时间和模型数；不刷新令牌，不上传密钥、令牌、账号信息或本地凭据文件内容。
- 离线运行时清理：工作区所有者和管理员勾选「显示离线运行时」后，可以点离线运行时行末的「删除」。确认弹窗会列出绑定在它上面的智能体，删除后这些智能体变为「未绑定运行时」，需要重新选择运行时才能继续运行；历史运行记录保留。在线运行时没有删除按钮；还有已认领或运行中运行的运行时也会被拒绝删除。之后在那台机器上重新启动执行端，会以新的运行时 ID 重新注册。
- 评论触发的运行显示在对应的评论线程中，可查看当前工具、展开近期步骤、打开完整日志或停止运行。智能体使用运行令牌发表的回复默认回到触发评论，可用 `--reply-to` 指定其他评论，或用 `--top-level` 单独发一条。回复到达后收起实时运行行，智能体在该轮产生的状态变更可展开查看。任务页顶端显示已认领或正在执行的智能体。完整运行页支持查看实时耗时、Token、上报费用和工具调用，缺失费用会标注为部分或未知。临时故障会自动重试一次，重试失败时，仍处于处理中的任务会退回待处理。归档智能体会取消其未结束的运行，历史记录仍可查看。
- 运行详情页的「收到的上下文」卡片记录本次运行认领时下发给执行端的内容摘要：模型、思考级别、运行模式、是否注入智能体指令、自定义参数数量、环境变量键名、任务与项目、工作流步骤、小队简报、已挂载技能（含附带文件数）以及工作区和智能体私有 MCP 服务的传输方式与环境变量、请求头键名。执行端开始运行时回报实际的工作区方式（临时工作目录、本地目录原地修改、本地并行隔离、Docker 容器沙箱隔离等）、隔离分支、已挂载技能数和是否续接会话，卡片随即显示「执行端已确认」；尚未回报时显示「等待执行端确认」。回执只保存键名和计数，不包含环境变量或请求头的值、运行令牌、命令参数、MCP 命令或网址以及项目资源路径。运行详情页同时支持一键导出脱敏的**单文件交互式 HTML 运行回放**或 **Mermaid 时序图**，便于离线归档、事故复盘与随 PR 附带审计记录。

### 本地目录隔离（3 种模式）与 Baton Ship 自动 PR 闭环

添加本地目录时可选择三种「使用方式」，绑定后也可以在项目资源里随时切换：

- **「原地修改（`in_place`，串行）」**：智能体直接在该目录中工作，同一目录的运行排队串行执行。
- **「并行隔离（`worktree`）」**：每次运行在执行端数据目录下新建独立的 Git Worktree 执行，不改动原目录的检出和工作区。从原目录 `HEAD` 起步的任务分支在运行前会把原目录里未提交的改动回放到 worktree；运行结束后，未提交的成果会自动提交到共享任务分支 `baton/<任务编号>`（编号转为小写）。同一任务的可写运行排队，后来的智能体能看到前人的提交。并行评审使用只读快照。子任务首次运行时如能找到同项目的父任务分支，就继承父任务的文件，随父任务交付 PR。可写运行先合入已完成的前置任务；小队任务由队长合入已完成的子任务。提示词列出冲突文件，任务动态列出本次未合入的来源。旧服务端未声明分支模型时沿用 `baton/<智能体>/<任务编号>`。运行详情页显示「交付分支」并可一键复制。智能体自行提交后仍有未提交文件时，这些文件另存到隐藏引用，在「未提交残留引用」中显示。
- **「容器沙箱隔离（`docker_worktree`）」**：在独立 Git Worktree 的基础上，将工作树挂载进一次性非特权 Docker 容器沙箱中运行智能体与测试命令，把不可信仓库构建脚本、依赖安装与文件系统写入严格限制在隔离工作树容器内，兼顾并行分支交付与宿主机隔离。

只有至少有一次提交的 Git 仓库才能使用 `worktree` 或 `docker_worktree` 并行隔离。所选目录是 Git 仓库且执行端支持时，弹窗会默认选中并行隔离。遇到未解决的合并冲突或无法交付分支时，运行标记为失败，worktree 保留在磁盘上，避免丢失改动。

在此基础上，可为项目本地目录开启 **Baton Ship（`auto_pr` 自动创建 Draft PR 与 CI 自动修复）**：
1. **Diff 密钥泄漏扫描**：运行完成提交分支后、推送远端前，`baton daemon` 自动扫描本次新增 `git diff` 行中的高置信度敏感凭据（OpenAI/Anthropic `sk-*`、GitHub/GitLab PAT、AWS `AKIA*`、Slack 令牌、PEM 私钥、Baton `bat_*` 令牌等，自动跳过 `vendor/`、`node_modules/` 与锁文件）；一旦命中立即阻断远端推送并以 `ship_secret_detected` 标记失败（仅上报规则名与文件路径，绝不回显或落库密钥明文）。
2. **自动推送与 Draft PR 创建**：扫描通过后自动推送 `baton/<任务编号>` 分支，通过本机或智能体配置的 `GITHUB_TOKEN` / `GH_TOKEN` / `GITLAB_TOKEN` 自动在 GitHub 或 GitLab 创建（或复用已有）**Draft PR / Draft MR**，并将 PR 链接写入运行详情与任务时间线（`pr_url`）。
3. **最多 3 轮 CI 失败自动修复（`baton issue ci-report`）**：CI 流水线可通过 `baton issue ci-report <任务编号> --status <passed|failed> [--check <检查名>] [--summary <日志摘要>] [--pr-url <PR地址>]` 回传构建结果；当状态为 `failed` 时，系统自动写入结构化 CI 评论并向负责智能体派发 `ci_fix` 自动修复运行（同一任务最多自动触发 **3 次** `ci_fix`，达到上限后标记 `limit_reached=true` 并交由人工介入）。

## 工作流交接、小队与私密对话

- 在自定义工作流中，可以为步骤指定智能体或小队并填写交接指令。任务进入该步骤时，系统自动交接并触发运行。没有项目且任务类型未绑定工作流的任务沿用默认工作流的步骤，进入人工验收步骤时仍会生成待审轮次。此类任务不触发自动交接。智能体可以用 `baton issue status` 推进任务，接手人仍是当前智能体时不会重复启动。待规划任务不会触发运行。
- 在任务评论中，用 `@` 选择智能体或小队来请求处理。评论框下方的收件人控件显示接收者和运行状态，提前选择「本次不会开始」可以把这一条作为普通备注发送。`/note` 开头的评论也只记录内容。预览依据当前任务、评论和运行状态，发送时会重新判断。同一任务中，发给同一接手人且小队上下文相同的评论会合并到一个排队运行。智能体忙碌时，可以选择「加入当前运行」「下一轮处理」「停下重来」或「这次不触发」。能否加入当前运行取决于引擎：Pi 1.6.1 通过 RPC 接收，Claude Code 通过流式输入接收，Codex 和 Grok 一次运行只读取一次提示，对话框会注明「此引擎不支持加入当前运行」，只能选下一轮处理。「已送达当前运行」只在引擎确认后显示：Pi 确认收到即算，Claude Code 要等它在当前工具调用或回复结束后把这条评论纳入对话并回显（最多等 2 分钟）。超时未被纳入的评论会从 Claude Code 的队列里撤回并标为「未能送达」，可以在运行详情里点「作为新运行发送」转到下一轮；执行端断线重连不会让同一条评论被处理两次。
- 任务时间线在加入当前运行的评论上显示「插话给 智能体名称」。执行端确认后，再显示「智能体名称 已读取」。CLI 的 `--steer` 和 MCP 的 `steer_agent_id` 接受智能体名称或 UUID，会自动补齐提及。名称前缀匹配多位可见智能体时会列出候选。结果中的 `delivery` 会说明已发到当前运行（`steered`）还是排队（`queued`）。
- 「小队」列表以卡片展示每个小队的协作模式、队长和成员头像。详情页用示意图说明协作模式，并按「队长」「队员」列出成员、职责和运行时在线状态；点「编辑小队」在弹窗中修改名称、指令、队长和成员职责。小队支持 **4 种协作模式**：
  1. **队长派单（`leader_dispatch`）**：任务先交由队长拆解，队长可在评论中 `@` 提及队员委派子工作，队员完成后回报队长汇总。
  2. **成员直接交接（`direct_handoff`）**：队员之间可在评论中 `@` 下一位队员接力处理；在同一对成员来回满 3 轮或同一任务 24 小时内满 20 次时自动升级转交队长裁决。
  3. **并行评审扇出与汇总（`parallel_review`）**：任务指派给小队后并发向所有非队长队员派发 `squad_parallel` 运行，待全部并行分支执行完毕后自动唤醒队长启动一次 `squad_synthesis` 汇总运行，收敛多视角结论。
  4. **主创-复核内循环（`maker_checker`）**：由队员担任主创（Maker，`squad_dispatch`）完成实现后自动交由队长担任复核人（Checker，`squad_review`）审查，复核不通过则退回队员迭代，复核通过后再完成交付。
  归档小队时，相关任务和工作流步骤会转给仍活跃的原队长，转移本身不会触发新运行。
- 在「对话」中可以与智能体私聊，页面会显示处理消息的运行端及其所有者。对话在工作区内仅创建者可见，执行所需的内容会发送到该运行端。回复实时显示。智能体回复时，可以选择「加进当前这轮」或「这轮结束后再开始」。客户端按用户记住上次选择，当前回复不支持引导时会排队。回复尚未产生输出时停止，原消息会恢复为草稿。对话可以归档、恢复或删除。
  - 新建对话时如果留空标题，先用首条消息的摘要作为标题。启用辅助模型后，它可以用你的语言生成最多 20 个字符的标题。成员设置的标题优先。
  - 对话、评论和文档的 Markdown 预览支持紧邻中日韩标点的强调语法。
  - 完整对话页和快捷对话浮窗都可以粘贴、拖放或通过「＋」上传图片和文件。上传完成后可以只发附件。消息里的图片会显示缩略图，其他文件可直接下载。无输出时停止回复，或编辑排队消息，附件会随草稿恢复。删除排队消息会释放附件。
  - 完整对话页和快捷对话浮窗按 `Enter` 发送，按 `Shift+Enter` 换行。`Cmd+Enter` 和 `Ctrl+Enter` 也可以发送。选择提及或技能时，`Enter` 确认高亮选项。输入法组词时保留确认键。
  - 排队消息显示在输入框上方。「编辑」撤回并恢复为草稿，「删除」撤回消息。有回复进行中时，队首可选择「立即发送」。确认后会停止当前回复，队首按原顺序开始。
  - 宽屏下「对话」是占满窗口高度的两栏：左侧是对话列表（新建、显示已归档、加载更多），右侧是选中的对话，消息区单独滚动，输入框固定在底部；窄屏下列表和对话分屏显示，对话页顶部可返回列表。
  - 对话顶栏显示智能体、模型（未指定时显示「默认模型」）和「在 机器名（所有者）上执行」。智能体未绑定运行端时，提示显示在输入框旁。空对话会给出几条开场建议，点击只会填入输入框，不会直接发送。
  - 正在进行的回复显示思考、处理工具或输入状态和已用时。工具步骤在运行中展开，完成后收起，点击可查看原始参数和输出。工具结束时如果引擎上报耗时，步骤会显示该耗时。历史回复显示耗时、时间和复制按钮。对话中引用的任务会显示当前编号、标题和状态，可打开任务或悬停查看详情。
  - 智能体登记跟进唤醒后，回复下方会显示「会回来汇报」、等待条件或时间，以及当前状态。输入框上方的等待条显示下一条唤醒，有多条待唤醒时还会显示数量。展开可查看全部记录，使用预设或自定义时间改期，也可取消、重试失败的唤醒或移除已结束的记录。等待条和「⋯」菜单都能打开定时唤醒预约表单。
  - 等待唤醒且没有回复进行中的对话会显示「等待回来汇报」。触发后的唤醒在排队时显示「唤醒汇报」和指令。开始处理后，对话中的「回来汇报」分隔线会注明触发原因，展开可以查看唤醒时保存的消息文本。
  - 辅助模型可为最新回复提供三条追问，并突出其中一条。点击建议旁的铅笔可填入输入框再编辑，也可点击「换一批」生成新建议。关闭辅助模型时，显示智能体随回复提供的建议。
  - 智能体在执行端使用各自的 CLI 凭据运行，服务端不保存成员或工作区的供应商凭据，也不代理智能体推理。运维人员可用 `BATON_ASSIST_LLM_BASE_URL`、`BATON_ASSIST_LLM_MODEL` 和可选的 `BATON_ASSIST_LLM_API_KEY` 配置这两项辅助功能。生成标题发送首条成员消息最多 4,000 个字符，生成追问发送该轮最近一条成员消息最多 4,000 个字符及已完成的助手回复最多 8,000 个字符。「换一批」还会发送上一批标签。基址或模型任一缺失时不发出辅助请求。
  - 侧栏「对话」显示未读对话数，查看回复后标读。对话列表可单独置顶、重命名、归档或打开智能体设置。正在回复的对话会在列表显示活动提示，「快捷对话」按钮也会显示可见的运行中对话数。列表时间按本地日期显示，今天显示时分，今年的其他日期显示月日，其他年份显示年月日。悬停可查看完整时间。
  - 对话列表、新建对话弹窗和对话顶栏都会在智能体旁标出它绑定运行时的 CLI（Pi、Claude Code、Codex、Grok），对话顶栏还显示 CLI 版本。
  - 未选中对话时，右侧列出工作区内未归档的智能体，每张卡片显示 CLI、模型和「在 机器名（所有者）上执行」，点「开始」即可新建对话并进入。没有可用的智能体时只显示空状态提示。
- 快捷对话：除「对话」页外，每个页面右下角都有「快捷对话」按钮，按 `⌘J`（macOS）或 `Ctrl+J`，或在命令面板选择「打开快捷对话」也能打开或收起。浮窗是非模态的，打开时仍可继续操作当前页面，也不会跳转页面：可以选一位智能体开始新对话（标题可选），在浮窗里发送、实时查看回复、停止或排队，草稿与完整对话页共用；顶部可切换最近的对话，「打开完整页」跳转到该对话并收起浮窗。`Esc` 或「关闭快捷对话」收起浮窗。切换工作区时浮窗状态会重置。「对话」页本身已是完整对话界面，因此不显示该按钮，`⌘J` 也不起作用。
  - 在任务或项目详情页，可点「把当前页加为上下文」为下一条消息加上引用。发送前可移除，离开该页会清除选择。对话输入 `@` 时优先列出当前页和最多八个最近访问的任务或项目。新一轮执行会收到引用任务的描述和近期评论，范围限于发信人当时可查看的任务。
  - 智能体详情页在「发起私密对话」旁有「快捷对话」按钮；小队详情页的成员名单里，每个未归档的智能体都有「对话」按钮。两者都会打开快捷对话浮窗，并把该智能体排在首位标为「推荐」。

## 命令行

以下说明假设 `baton` 已加入 `PATH`（安装方式见上文「多平台安装与构建」；本地开发也可在仓库根目录直接运行 `./server/bin/baton`）。

- `baton setup` 一键接入向导：支持 `--app-url`、`--server-url`、`--token`、`--workspace <网址名>` 等参数，自动保存地址配置、完成浏览器授权或 API 令牌登录、选定工作区，并在后台启动 `baton daemon`。
- `baton login` 打印授权链接并尝试打开浏览器。在网页中登录并授权后，命令行会保存凭据。
- `baton login --token` 使用网页中创建的 API 令牌登录。命令从 `BATON_TOKEN` 或标准输入读取令牌。通过标准输入提供的令牌会保存到本地，从环境变量读取的令牌仅用于当前命令。
- `baton version` 显示版本。
- `baton update` 检查并升级 `baton` 可执行文件（支持 `--check`、`--source auto|server|github`、`--force`、`--restart-daemon`）。
- `baton config get` 读取本地设置，`baton config set` 修改设置（如 `server_url`、`app_url`、`auto_update`）。
- `baton whoami` 显示当前账号和所选工作区。
- `baton workspace list` 列出可访问的工作区，`baton workspace use <网址名>` 选择工作区。
- `baton mcp serve` 启动基于标准输入输出的 MCP（Model Context Protocol）服务，供 IDE 与本地编码助手直接查询任务、验收条件、评论、智能体与小队并回写交付。
  用 `baton_issue_dependencies` 列出前置任务，用 `baton_add_issue_dependency` 添加，用 `baton_remove_issue_dependency` 解除。创建任务时可通过 `baton_create_issue` 的 `depends_on` 字段指定前置任务。
- `baton mcp connect <cursor|claude-desktop|claude-code|vscode|windsurf>` 一键将 Baton MCP 服务写入对应客户端配置：
  ```sh
  baton mcp connect cursor
  baton mcp connect claude-desktop
  baton mcp connect claude-code
  baton mcp connect vscode
  baton mcp connect windsurf
  ```

命令行默认使用服务端网址 `http://127.0.0.1:8080` 和网页网址 `http://127.0.0.1:3000`。如果改了服务端或网页的端口，可以在 `baton setup` 中传入 `--server-url` 和 `--app-url`，或分别用 `baton config set server_url '<服务端网址>'` 和 `baton config set app_url '<网页网址>'` 更新地址。

命令失败时，错误信息写入标准错误，退出码表示失败的类别，脚本可以据此分支：

| 退出码 | 含义 |
| --- | --- |
| `0` | 成功。 |
| `1` | 其他错误：网络、读写文件、冲突、限流、服务端错误或命令被中断。 |
| `2` | 命令行用法错误（未知的命令或参数、参数个数不对、参数或配置值无效、未选择工作区），或服务端以 `400`（错误码 `validation`）拒绝了请求参数。 |
| `3` | 未登录、令牌格式错误或被拒绝、命令需要个人登录，或服务端返回 `401` / `403`。 |
| `4` | 服务端返回 `404`，或指定的工作区不存在。 |

### 任务、评论、智能体、运行时与项目

登录并用 `baton workspace use <网址名>` 选择工作区后，可以运行以下命令。

```sh
baton issue list --status todo --status in_progress --assignee me --limit 50
baton issue get BAT-12 --output json
baton issue create --title "检查发布流程" --description-file ./description.md --depends-on BAT-10 --depends-on BAT-11
baton issue update BAT-12 --description-file ./updated-description.md --revision 2
baton issue dependency list BAT-12
baton issue dependency add BAT-12 BAT-11
baton issue dependency remove BAT-12 BAT-11
baton issue status BAT-12 in_progress
baton issue assign BAT-12 me
baton issue assign BAT-12 agent:<智能体 UUID>
baton issue comment add BAT-12 --body "开始检查"
baton comment add BAT-12 --steer '<智能体 UUID>' --body '请同时检查更新日志。[@审核员](mention://agent/<智能体 UUID>)'
baton issue comment list BAT-12
baton issue ci-report BAT-12 --status failed --check "ci/test" --summary "单元测试失败" --pr-url https://github.com/org/repo/pull/42
baton agent list
baton runtime list
baton runtime models '<运行时 UUID>'
baton skill list
baton status list
baton project list
baton squad list
```

前置任务命令和可重复传入的 `--depends-on` 均接受任务编号或 UUID。已指派的任务会等所有前置任务完成后自动开始，前置任务被取消时会继续等待。接力官可以为本工作区的任意任务设置前置任务，队长只能为自己的任务和直接子任务设置。

用 `baton squad get <小队 UUID>` 查看队长和成员；`--assignee` 与 `baton issue assign` 支持 `me`、`none`、`member:<UUID>`、`agent:<UUID>` 和 `squad:<UUID>`（智能体与小队的 UUID 可由 `baton agent list`、`baton squad list` 查询）。

对应 MCP 工具有 `baton_update_issue`、`baton_add_comment`、`baton_create_agent`、`baton_list_runtimes` 和 `baton_list_runtime_models`。接力官运行可以编辑本工作区任务的标题或描述，其他任务运行只能编辑自己的任务。创建智能体和查询运行时模型需要工作区管理员身份，管理员发起的接力官运行也可使用。

默认显示表格。任务、评论和小队表格在能查到成员、智能体或小队名称时显示名称，否则回退显示类型和 ID。`--output json` 输出接口返回的对象或列表，可供脚本使用，访问令牌会在 JSON 的键和值中隐藏。此格式可能包含控制字符，请通过管道传给下游程序，避免直接在终端查看。任务列表还有更多结果或评论列表被截断时，提示写入标准错误。创建任务可不填描述，填写时可选 `--description`、`--description-file` 或用单独的 `-` 从标准输入读取。添加评论需要在 `--body`、`--body-file` 和 `-` 中选择一种，也可用 `--reply-to <评论 UUID>` 回复。创建时省略 `--project` 和 `--assignee` 会沿用服务端规则，显式传入 `none` 则指定为空。

### 启动执行端与导入技能

在要运行智能体的机器上安装、配置至少一种智能体 CLI（Pi 1.6.1、Claude Code、Codex、Grok 或支持离线本地模型的 `PraisonAI` / `praisonai-code`）后，即可将该机器接入工作区。同一个工作区可以接入任意多台客户端机器，数量不限；执行端主动向服务端发起出站 HTTP / WebSocket 连接（客户端机器无需公网入站端口），上线后会出现在所选工作区的「运行时」页面。

- **本机一键接入**：
  ```sh
  baton setup --workspace <网址名>
  ```
- **另一台 macOS / Linux 客户端机器接入**（请确保服务端已运行 `make cli-dist` 并以 `BATON_ENV=production`、反向代理或组网隧道暴露可访问地址）：
  ```sh
  curl -fsSL <地址>/api/cli/install.sh | sh
  baton setup --server-url <服务端网址> --token --workspace <网址名>
  ```
- **另一台 Windows 客户端机器接入（PowerShell）**：
  ```powershell
  irm <地址>/api/cli/install.ps1 | iex
  baton setup --server-url <服务端网址> --token --workspace <网址名>
  ```

一个执行端可以同时接入多种 CLI。默认依次探测 `pi`、`claude`、`codex` 和 `grok`（运行 `--version`），每种可用的 CLI 各注册为一个运行时，在「运行时」、智能体和小队页面以「Pi」「Claude Code」「Codex」「Grok」标识和版本号区分；探测失败的 CLI 会在日志中提示并跳过，没有任何可用的 CLI 时执行端报错退出。新建智能体时选择对应的运行时即可决定由哪种 CLI 执行。

除通过 `baton setup` 自动在后台启动外，也可以单独管理执行端守护进程与开机自启：

```sh
baton daemon start -d --machine-name "开发机" --browse-root "$HOME/projects" --max-concurrency 2
baton daemon status
baton daemon logs -f
baton daemon stop
baton daemon autostart enable
baton daemon autostart status
baton daemon autostart disable
```

- `baton daemon start -d`（或 `--background`）：在后台独立启动执行端，关闭终端后继续保持在线；省略 `-d` 时在当前终端前台运行。
- `baton daemon status`：查看后台执行端运行状态、PID 与日志路径。
- `baton daemon logs -f`：实时追踪执行端日志（省略 `-f` 输出最近日志）。
- `baton daemon stop`：停止后台执行端。
- `baton daemon autostart enable|disable|status`：启用、停用或查看系统登录/开机自动启动（macOS 配置 LaunchAgent，Linux 配置用户级 systemd 服务）。

| 参数 | 说明 |
| --- | --- |
| `-d`, `--background` | 将执行端放入后台作为守护进程运行。 |
| `--machine-name` | 网页上显示的机器名称，默认取主机名。 |
| `--browse-root` | 允许通过网页浏览和绑定的本地目录根路径，默认为执行端用户的主目录。建议指定专用的项目目录。 |
| `--data-dir` | 保存执行端身份、工作树和会话等本地数据，默认为 `$BATON_HOME/daemon`，未设置 `BATON_HOME` 时为 `~/.baton/daemon`。 |
| `--max-concurrency` | 执行端同时运行的任务数，范围为 1 到 16，默认为 2。 |
| `--auto-update` | 是否开启后台自动更新检查（默认读取配置 `auto_update`，初始为 `true`；也可设环境变量 `BATON_AUTO_UPDATE=0` 关闭）。 |
| `--clis` | 要接入的 CLI，逗号分隔，可选 `pi`、`claude`、`codex`、`grok`、`praisonai`，例如 `--clis pi,claude,praisonai`。省略时，若指定了任一可执行文件（参数或环境变量），只接入这些 CLI；都未指定时自动探测所有已安装引擎。 |
| `--pi-binary` | 指定 Pi 可执行文件。省略时读取 `BATON_PI_BINARY`，再缺省时从 `PATH` 查找 `pi`。 |
| `--claude-binary` | 指定 Claude Code 可执行文件。省略时读取 `BATON_CLAUDE_BINARY`，再缺省时从 `PATH` 查找 `claude`。 |
| `--codex-binary` | 指定 Codex 可执行文件。省略时读取 `BATON_CODEX_BINARY`，再缺省时从 `PATH` 查找 `codex`。 |
| `--grok-binary` | 指定 Grok 可执行文件。省略时读取 `BATON_GROK_BINARY`，再缺省时从 `PATH` 查找 `grok`。 |
| `--praisonai-binary` | 指定 PraisonAI 可执行文件。省略时读取 `BATON_PRAISONAI_BINARY`，再缺省时从 `PATH` 查找 `praisonai-code`。 |

**离线与本地大模型接入（`PraisonAI` + `Ollama` / `vLLM` / `LM Studio`）**：安装 `praisonai-code` 并搭配本机或内网的 `Ollama`、`vLLM`、`LM Studio` 等开源模型推理端，即可在离线/内网环境中无云端 API 依赖地执行任务与小队协作：

```sh
ollama pull qwen2.5-coder:32b
pip install praisonai-code
baton daemon start -d --clis praisonai
```

Grok 以单轮模式执行，支持流式日志、取消、按会话 ID 续接和通过 Baton CLI 签名回写任务评论。提示通过随运行清理的私有文件传入。用量优先读 Grok 按模型上报的汇总，缺少费用字段时显示为未知。Baton 在提示中列出已挂载的技能路径。Grok CLI 1.0.92 的单轮入口使用本机 MCP 配置，暂不接收 Baton 管理的每次运行 MCP 配置。

`baton skill import <路径>` 接受单个 `SKILL.md`、包含它的目录或 ZIP。可用 `--name` 和 `--description` 覆盖技能元数据。遇到同名技能默认停止（`abort`），也可用 `--on-conflict=overwrite|rename|skip` 选择处理方式。

```sh
baton skill import ./release-check --on-conflict=rename
```

在仓库根目录运行 `baton skill import ./skills/brainstorming` 可把中文头脑风暴技能添加到当前工作区，也可在技能库上传文件。在智能体的「技能」中绑定后，它可在各轮运行中使用这项技能。要明确指定本轮，在对话输入框键入 `/`，选择 `/brainstorming`，再发送消息。这次选择只随这条消息生效。若智能体正在回复，这条消息会排队，轮到它时再加载技能。[技能文件](skills/brainstorming/SKILL.md)

执行端为每次运行向子进程注入 `BATON_RUN_TOKEN`、`BATON_API_URL` 和 `BATON_WORKSPACE_ID`。命令行凭这三个环境变量访问本次运行关联的任务，可以在授权范围内读取任务、发表评论和更新状态。服务端按令牌确定智能体身份。运行令牌与个人凭据隔离，执行中的命令不会读取用户的本地登录配置，令牌也不会写入提示词、日志或配置。运行结束或取消后，令牌失效。

运行认领响应的 JSON 大小上限为 64 MiB，包含智能体启用的全部技能及其附件。超出上限时，服务端撤销本次签发的令牌并将运行放回队列。

## 运行检查

```sh
pnpm install
pnpm exec playwright install chromium
make db-up
make check
```

`make check` 依次运行启用竞态检测的 Go 测试、前端与端到端测试代码的类型检查和静态检查、单元与组件测试、生产构建和 Playwright 测试，遇到失败立即停止。只运行端到端测试时，使用 `pnpm test:e2e`。

端到端测试会重建并迁移名为 `baton_e2e` 的数据库。数据库主机和端口取自 `BATON_DATABASE_URL`，缺省时使用 `127.0.0.1` 和 `BATON_DB_PORT`（默认 `5433`）。测试只接受回环主机名。测试会自行启动服务端和网页，并在结束时停止这两个进程。服务端默认使用 `18080`，网页默认使用 `13000`。如果端口已被占用，可以运行 `BATON_E2E_SERVER_PORT=28080 pnpm test:e2e`，或通过 `BATON_E2E_WEB_PORT` 修改网页端口。测试使用同一个测试数据库，请一次只运行一套。启动与构建日志在 `.baton-e2e/`。附件写入测试专用的临时目录，结束时删除。智能体端到端测试启动独立的真实执行端，由确定性的假 Pi 提供输出，覆盖 RPC 会话恢复、实时引导、私密对话，在临时 Git 仓库上以并行隔离模式运行并交付任务分支，用量分析的统计范围隔离、工作区额度预算的设置与清空、执行端供应商就绪状态的实时检查（不回传凭据）和离线运行时的删除，以及运行上下文回执的执行端确认与密钥脱敏。多 CLI 测试让同一个执行端同时接入假 Pi、假 Claude Code 和假 Codex，检查三个运行时同时在线、各自的标识与版本、Claude Code 与 Codex 的供应商就绪状态，以及分别绑定到 Claude Code 和 Codex 的智能体完成任务运行后的输出、用量和上下文回执。Grok 测试使用假 Grok 覆盖发现、模型列表、签名评论回写、运行日志、缺失费用及取消。端到端测试使用假 CLI。界面测试还覆盖外观主题的切换与刷新后保持、侧栏快捷新建任务，用命令面板键盘搜索并打开任务、切换深色外观，以及在任务页用快捷对话浮窗与假 Pi 实时对话、跳转到完整对话页，并从小队成员名单打开预选智能体的浮窗。测试准备完成后运行时只访问本机服务，Go 构建使用本机已缓存的依赖。

## 项目文档与开源治理

- [系统设计文档](docs/architecture/design.md)
- [架构治理与 ADR](docs/architecture/governance-ledger.md)
- [仓库开发规范](AGENTS.md)
- [贡献指南](CONTRIBUTING.md)
- [安全策略](SECURITY.md)
- [Apache-2.0 许可证](LICENSE)

### 文档讨论

选中正文后点「评论」，即可在右侧讨论栏看到带原文引用的草稿。原文会持续高亮，点击已保存的高亮可打开对应讨论。按 Enter 或 Cmd/Ctrl+Enter 发送，Shift+Enter 换行，Esc 取消。文档标题栏显示未解决的数量，可以在讨论栏解决或重新打开讨论。

在讨论里 @ 智能体即可请它编辑文档，最终回复由接力发回原讨论。这类运行只能读取任务数据，接力官也遵循这一规则。能查看文档的成员可以看到当前步骤、运行时长和完整日志，发起运行的成员可以停止运行。

智能体通过 `baton doc edit --new-file` 或 `baton doc update --content-file` 传入多行 Markdown，保留实际换行和原文中的反斜杠。MCP 工具直接接受 Markdown 字符串。

### 实时文档协作服务的升级

升级前备份 PostgreSQL 和协同状态卷。运行迁移后，Go 服务负责正文和历史，单个 Node 服务负责实时会话。运行 `openssl rand -hex 32` 生成随机密钥；密钥短于 32 字节时 Go 使用单人模式。把同一份密钥写入部署环境的 `BATON_COLLAB_SECRET`，配置 `BATON_COLLAB_URL=http://collab:8081`、`BATON_COLLAB_INTERNAL_ADDR=0.0.0.0:8082`，然后执行：

```sh
docker compose --env-file deploy/.env.prod -f deploy/docker-compose.prod.yml --profile collab up -d --build
```

内部接口和协同服务端口仅供容器之间访问。使用二进制发布包时，核对同一版本的 SHA256SUMS，再用 Node 22.13 或更新版本运行 `node baton-collab.cjs`。给 Node 配置共享密钥、`BATON_COLLAB_INTERNAL_URL` 和可持久保存的 `BATON_COLLAB_STATE_DIR`。升级时先向协同进程发送 SIGTERM，等待退出后替换包，并复用原目录。Go 缺少服务地址或密钥时文档使用单人模式。本地开发可单独运行 `make collab-dev`。
