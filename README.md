# 接力（Baton）

接力是一个让人和智能体在工作流中协作、交接任务的平台。在网页中登录并创建工作区后，可以用看板和列表管理任务，也可以授权命令行访问工作区。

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

在 `.env` 中设置 `BATON_DEV_VERIFICATION_CODE` 才会启用固定验证码。示例配置已将它设为 `888888`。启用后，任何能打开登录页面的人都能以任意邮箱身份登录，因此 `BATON_HOST` 和 `BATON_APP_URL` 都必须使用回环主机名。删除该设置后，开发模式会生成随机验证码，并写入服务端日志。

**接力目前仅供开发者在自己的机器上运行，生产模式也不宜暴露在互联网上。** 目前没有邮件投递，验证码会写入服务端日志，且发送频率只按邮箱地址限制。服务端无法撤销会话，命令行登录会通过本机重定向网址返回令牌。

## 工作区里的任务

- 在「项目」中新建项目、关联 Git 仓库并指定分支或提交。项目页显示任务进度、仓库和该项目的看板。
- 只有工作区所有者和管理员可以在「状态库」中新增状态或调整分类内的顺序，也可以在「工作流」中选择步骤和设定交接成员。普通成员可以查看状态库和工作流。项目可以使用默认或自定义工作流。切换工作流时，如果原有任务所在的状态在新流程中缺失，页面会要求选择迁移目标。
- 「任务」提供看板和列表。可按项目、状态、负责人和优先级筛选，也可以搜索标题。在看板上可拖动任务调整顺序和状态，也可以用卡片的移动菜单。移动会交接给其他成员时，页面会先请你确认。
- 打开任务可以编辑 Markdown 描述、设置负责人和日期、创建子任务及查看完成进度。评论支持回复、用 `@` 提及成员和添加附件。描述和评论里可以显示上传的图片，其他附件可从文件链接下载。
- 在任务页点击「置顶」，可从侧栏快速回到该任务。可以在侧栏调整置顶顺序或取消置顶。

附件保存在 `BATON_STORAGE_DIR` 指定的目录，默认是服务端启动目录下的 `./data/storage`。请将该目录与 PostgreSQL 数据库一起备份。单个附件的大小上限默认为 25 MiB，可通过 `BATON_MAX_UPLOAD_MB` 设为 1 到 1024 MiB。 服务端检测到上传请求体读取中断时，将错误归为文件字段的 `400 validation`。

通过 `PATCH /api/issues/{issue}` 替换描述附件时，需在 `description_attachment_ids` 之外提交当前 `revision`。版本已过期时，接口返回 `409 stale_revision`。附件集合、标题或描述有实际改动时，同一次请求只增加一次版本号。未绑定的上传文件和评论附件只允许上传者或工作区所有者、管理员删除。工作区成员可以通过编辑描述附件集合或直接调用 `DELETE /api/attachments/{id}` 删除描述附件。两种方式都会增加任务版本号，并记录操作者的 `description_changed` 动态，即使描述文字没有改动。

看板和任务页通过 WebSocket 接收工作区变更，断线重连后会重新查询数据。实时通道每 30 秒检查一次是否需要发送心跳，发送队列中有待发送消息时会跳过应用心跳。退出登录或撤销访问令牌时，服务端会关闭该用户在所有工作区的实时连接，仍有有效凭证的客户端可以重连。

页面默认连接自身来源下的 `/api/realtime`。如果前置代理不转发 WebSocket 升级请求，可以在构建网页时设置 `NEXT_PUBLIC_BATON_REALTIME_URL`，指定绝对 `ws://` 或 `wss://` 地址。覆盖地址必须与网页使用同一个主机名，因为登录 Cookie 绑定在主机名上。地址可以使用不同的端口或路径。`BATON_ALLOWED_ORIGINS` 可用逗号分隔列出额外允许连接 WebSocket 的网页来源，每项包括协议、主机和可选端口。服务启动时会将来源的协议和主机转为小写，并移除默认端口和末尾斜杠。 `BATON_APP_URL` 和 `BATON_ALLOWED_ORIGINS` 中的国际化域名须使用 ASCII（Punycode）形式，IP 地址须使用浏览器发送的规范形式。

## 智能体与执行端

- 在「智能体」中配置执行端、模型、指令、并发数、技能与 MCP。点击「一句话生成智能体」并选择在线执行端，即可从任务描述生成草案，编辑后再保存。
- 「技能库」支持四种添加方式。可以手动编写，从本地上传 `SKILL.md`、目录或 ZIP，从 GitHub 地址导入，或从在线执行端发现并复制。遇到同名技能时，可以停止、覆盖并保留原有绑定、另存或跳过。技能可能包含脚本，脚本以执行端的操作系统用户身份运行，没有沙箱隔离。请确认来源可信后再绑定启用。
- 在工作区「MCP 服务」中配置共享服务，再到智能体详情页分配。详情页也能配置仅此智能体使用的私有服务。出现同名服务时，优先使用智能体私有配置，其次是工作区共享配置，再次是本机 CLI 配置。已保存的密钥值不会回显，可以替换或清除。
- 「运行时」显示已注册机器的在线状态、CLI 版本、并发数和最近心跳。在项目中选择「添加本地目录」，可以通过在线执行端浏览目录并绑定项目资源。
- 将任务分配给智能体时，待规划（`backlog`）任务移出该状态后才会触发运行。任务页显示运行记录和触发来源。点开「查看执行日志」可实时查看输出、工具调用和用量，也可停止排队中或执行中的运行。临时故障会自动重试一次，重试失败时，仍处于处理中的任务会退回待处理。归档智能体会取消其未结束的运行，历史记录仍可查看。

## 命令行

运行 `make cli` 生成 `server/bin/baton`。以下命令假设已将该目录加入 `PATH`，也可以在仓库根目录将 `baton` 写成 `./server/bin/baton`。

- `baton login` 打印授权链接并尝试打开浏览器。在网页中登录并授权后，命令行会保存凭据。
- `baton login --token` 使用网页中创建的 API 令牌登录。命令从 `BATON_TOKEN` 或标准输入读取令牌。通过标准输入提供的令牌会保存到本地，从环境变量读取的令牌仅用于当前命令。
- `baton version` 显示版本。
- `baton config get` 读取本地设置，`baton config set` 修改设置。
- `baton whoami` 显示当前账号和所选工作区。
- `baton workspace list` 列出可访问的工作区，`baton workspace use <网址名>` 选择工作区。

命令行默认使用服务端网址 `http://127.0.0.1:8080` 和网页网址 `http://127.0.0.1:3000`。如果改了服务端或网页的端口，登录前分别用 `baton config set server_url <服务端网址>` 和 `baton config set app_url <网页网址>` 更新地址。

### 任务、评论、状态和项目

登录并用 `baton workspace use <网址名>` 选择工作区后，可以运行以下命令。

```sh
baton issue list --status todo --status in_progress --assignee me --limit 50
baton issue get BAT-12 --output json
baton issue create --title "检查发布流程" --description-file ./description.md
baton issue status BAT-12 in_progress
baton issue assign BAT-12 me
baton issue comment add BAT-12 --body "开始检查"
baton issue comment list BAT-12
baton status list
baton project list
```

默认显示表格。评论列表在能查到成员姓名时显示姓名，否则显示作者类型和 ID。`--output json` 输出接口返回的对象或列表，可供脚本使用，访问令牌会在 JSON 的键和值中隐藏。此格式可能包含控制字符，请通过管道传给下游程序，避免直接在终端查看。任务列表还有更多结果或评论列表被截断时，提示写入标准错误。创建任务可不填描述，填写时可选 `--description`、`--description-file` 或用单独的 `-` 从标准输入读取。添加评论需要在 `--body`、`--body-file` 和 `-` 中选择一种，也可用 `--reply-to <评论 UUID>` 回复。创建时省略 `--project` 和 `--assignee` 会沿用服务端规则，显式传入 `none` 则指定为空。

### 启动执行端与导入技能

先用个人访问令牌登录并选择工作区。在执行机器安装、配置 Pi 1.6.1，再运行以下命令。执行端在前台运行，启动后会出现在所选工作区的「运行时」页面。

```sh
baton daemon start --machine-name "开发机" --browse-root "$HOME/projects" --max-concurrency 2
```

| 参数 | 说明 |
| --- | --- |
| `--machine-name` | 网页上显示的机器名称，默认取主机名。 |
| `--browse-root` | 允许通过网页浏览和绑定的本地目录根路径，默认为执行端用户的主目录。建议指定专用的项目目录。 |
| `--data-dir` | 保存执行端身份、工作树和会话等本地数据，默认为 `$BATON_HOME/daemon`，未设置 `BATON_HOME` 时为 `~/.baton/daemon`。 |
| `--max-concurrency` | 执行端同时运行的任务数，范围为 1 到 16，默认为 2。 |
| `--pi-binary` | 指定 Pi 可执行文件。省略时读取 `BATON_PI_BINARY`，再缺省时从 `PATH` 查找 `pi`。 |

`baton skill import <路径>` 接受单个 `SKILL.md`、包含它的目录或 ZIP。可用 `--name` 和 `--description` 覆盖技能元数据。遇到同名技能默认停止（`abort`），也可用 `--on-conflict=overwrite|rename|skip` 选择处理方式。

```sh
baton skill import ./release-check --on-conflict=rename
```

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

端到端测试会重建并迁移名为 `baton_e2e` 的数据库。数据库主机和端口取自 `BATON_DATABASE_URL`，缺省时使用 `127.0.0.1` 和 `BATON_DB_PORT`（默认 `5433`）。测试只接受回环主机名。测试会自行启动服务端和网页，并在结束时停止这两个进程。服务端默认使用 `18080`，网页默认使用 `13000`。如果端口已被占用，可以运行 `BATON_E2E_SERVER_PORT=28080 pnpm test:e2e`，或通过 `BATON_E2E_WEB_PORT` 修改网页端口。测试使用同一个测试数据库，请一次只运行一套。启动与构建日志在 `.baton-e2e/`。附件写入测试专用的临时目录，结束时删除。智能体端到端测试启动独立的真实执行端，由确定性的假 Pi 提供输出。测试准备完成后运行时只访问本机服务，Go 构建使用本机已缓存的依赖。

## 项目文档

- [设计文档](docs/superpowers/specs/2026-11-26-agent-collab-platform-design.md)
- [仓库开发规范](AGENTS.md)
