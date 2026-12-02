# Collaborative Docs Phase 3 Browser Implementation Plan

**Goal:** Edit one document concurrently from web or desktop, retain drafts across transport failures, and keep the existing solo editor usable.

**Architecture:** The document workspace requests a scoped grant. Only an enabled grant imports the Hocuspocus/Yjs binding. The rich editor keeps its existing schema, rendering, menus and decorations. The service owns the live body and its attribution. The revision-aware solo session owns title changes and recovery.

**Spec:** 2026-12-02 collaborative docs design §§1.1, 4.5, 4.6 and 5, plus the phase 3 server plan's browser contract.

## Tasks

- [x] Test and implement authenticated ticket parsing and verify the desktop bridge forwards the collaboration upgrade.
- [x] Test live binding, named awareness, local undo, IME and admission. Reuse the body view and defer transitions through compositions and pending saves.
- [x] Test recovery from disconnect, dead service, epoch change and revoked access. Preserve revision and draft across transitions.
- [x] Exercise simultaneous editing, agent writes, attribution, title and existing document tools with real processes. Verify desktop production renderer and route chunks.
- [x] Run make check against an isolated PostgreSQL 17 database and record all eighteen outcomes, failures and cleanup.

## Verification

Run both existing phase suites on the merged tree before implementation. Keep solo e2e tests running with collaboration disabled. Enable the sidecar only for live cases, control its process from the harness, and check bound ports before running Playwright. Compare route manifests against phase 2. Clean only outputs and resources created by this run.

## 验收记录

### 合并后的起点

先在 `a244791` 安装锁文件依赖。二期编辑器 27 项、视图 909 项和三期协作服务 6 项单元测试全部通过。另以独立 PostgreSQL 17 运行 `TestLiveDocumentProcesses`，20 项真实 Go/Node 对接用例全部通过，之后开始浏览器改动。

### 验收用例

同一条用例同时覆盖的行为分别列在对应需求下。工作区双人用例通过两套浏览器上下文保持各自的登录、选区和套接字；首次同步超时、超限准入、禁用协作等用例在需要的上下文中验证。桌面用例从回环桥加载生产 Vite 资源，第二端通过 Web 加入。

| 需求 | Playwright 用例名 | 实际断言 |
| --- | --- | --- |
| 1 | live paragraphs, named cursors, attribution, local undo and titles converge | 两人并行修改不同段与同一段，两边均显示对方的具名光标，两端去掉光标装饰后的段落与数据库 Markdown 相等。 |
| 2 | an agent patch preserves the cursor and pending typing and records its own revision | 真实运行令牌调用 edit；保持原光标继续输入，智能体头像短暂显示，第三版单独记录补丁。 |
| 3 | live paragraphs, named cursors, attribution, local undo and titles converge | 保存后两个浏览器的两段分别带各自作者 ID、头像和色条。 |
| 4 | service death, solo saves and a concurrent direct write recover exactly once | SIGKILL 后继续输入，回退后通过 API 保存；重启后自动加入，内容只出现一次。 |
| 5 | service death, solo saves and a concurrent direct write recover exactly once | 停机期间第二个成员直接写另一段，最后同时保留检查点输入、断线输入、单人输入和直接写入。 |
| 6 | solo documents open without a live socket or provider chunk and shared routes stay within phase 2 sizes | 真实禁用票据返回后没有协作 WebSocket 或 provider 脚本请求，二期测试原样通过。 |
| 7 | a transport interruption synchronizes offline typing once | 只断开一个浏览器的协作套接字，显示重连，另一个在线浏览器与数据库都只收到一次期间输入。 |
| 8 | stalled first sync saves what was typed through the solo editor, {visitor_limit, workspace_limit, document_limit} preserves a draft typed during admission | 首同步超过 8 秒，以及 visitor_limit、workspace_limit、document_limit 三个独立拒绝测试，均保留等待期间的输入。 |
| 9 | live paragraphs, named cursors, attribution, local undo and titles converge | 两人交错写入后使用本机撤销，另一人的改动保留。 |
| 10 | live paragraphs, named cursors, attribution, local undo and titles converge | 标题经 API 更新，在另一页刷新；正文 Markdown 保持原值。 |
| 11 | a legacy oversized document uses only the solo editor | 用旧数据夹具建立大于 2 MiB 的正文；真实票据禁用协作，编辑器可用。 |
| 12 | a renewed epoch retains a disconnected draft | 在旧连接阻止未确认输入到达服务端，重置 PostgreSQL 中的纪元状态并由第二人加入；新连接自动恢复，完整草稿只保存一次。 |
| 13 | remote edits during IME composition preserve both paragraphs and access revocation closes the editor | Chromium 输入法组合期间收到对方修改同段和不同段的真实帧，提交后两组中文各出现一次。 |
| 14 | remote edits during IME composition preserve both paragraphs and access revocation closes the editor；removal from a private project disconnects its editor | 工作区成员和私有项目成员被移除都失去编辑器与读取权限；私有项目另有独立页面测试。 |
| 15 | live paragraphs, named cursors, attribution, local undo and titles converge | 两端首次同步后读取文档，仍为第一版。无界面真实进程用例也覆盖空操作加入和离开。 |
| 16 | discussion anchors, block and mention menus and image paste reach a second editor | 两端共享讨论锚点、标题块、文档提及、粘贴和拖入的图片；实测 Mermaid 图、HTML 沙箱、大纲与更多菜单。 |
| 17 | the production desktop renderer converges through its loopback bridge | Chromium 加载生产 Vite renderer，通过真实 Electron BridgeServer 回环源升级到 /api/collab，与 Web 会话双向收敛。 |
| 18 | solo documents open without a live socket or provider chunk and shared routes stay within phase 2 sizes | 按路由首屏清单核算三条路由，并监听未启用文档的网络请求。 |

### 实现选择与契约

- 入场时继续使用可输入的二期编辑器。首次同步超过 8 秒即回到单人保存。临时断线保留本机 Yjs 状态并显示「重新连接中…」；持续 8 秒后携草稿回退。遇到仍可重试的故障每 5 秒重新申请票据，纪元过期立即申请。重绑前等本地组合输入和单人待保存修改结束。
- 协作使用 `body` 片段。Yjs 撤销管理器只跟踪本地正文修改，接管键盘与原生历史输入。组合输入期间排队收到的帧，提交后按序处理。具名选区使用 `authorColor`，头像复用已有控件和服务端身份，智能体退出 awareness 后头像随之消失。
- Go 的仅标题 PATCH 可以越过只改动正文的版本，前提是标题与请求所依据的版本相同。并发修改同一标题仍返回冲突。Node 服务恢复时可以识别已在单人稿中出现且被继续扩写的检查点插入，避免重复恢复文字。现有票据、WebSocket、纪元、片段及 awareness 契约保持兼容，沿用数据库版本 063。
- 桌面使用页面自身的回环地址打开 `/api/collab`，现有 Electron `BridgeServer` 已代理所有 `/api/*` WebSocket upgrade。测试覆盖 upgrade 路径以及生产渲染器双端收敛。Web 的协作模块只在文档收到已启用票据后动态导入。

### 首屏 JavaScript

从同一检出目录内用 `git archive 5e4c592` 还原二期文件，以同一 Node 24、pnpm 锁文件安装方式和 Next 生产构建命令生成清单。每条路由对 `rootMainFiles` 和 client reference manifest 中的 JavaScript 取并集，统计文件原始字节数。相同的 32 条路由全部缩小：25 条各减少 9,391 B，6 条各减少 9,392 B，全局错误页减少 21 B。

| 路由 | 二期（B） | 三期（B） | 减少（B） |
| --- | ---: | ---: | ---: |
| /[slug]/inbox | 2,632,355 | 2,622,964 | 9,391 |
| /[slug]/issues | 2,632,355 | 2,622,964 | 9,391 |
| /[slug]/chats | 2,632,355 | 2,622,964 | 9,391 |

协作 chunk `18x3-r4tlb28-.js` 为 171,500 B，出现在 0/32 条路由的首屏清单中。禁用协作时，文档页实际网络记录中的协作 chunk 和协作 WebSocket 请求也都是 0。三条路由还通过了二期验收计划记录的 2,632,244 B 上限。

### 性能与验证边界

带正常分词、超过 2 MiB 的旧文档在完整门禁中进入单人编辑器。另以 2,097,153 个连续的 `x` 单独运行真实浏览器探针，页面保留全部字符，获取禁用票据花了约 32.9 秒，正文在导航后 32,951 毫秒可见；该极端输入曾超过原探针的 30 秒超时。中文组合输入通过 Chromium CDP 触发，桌面验证运行生产渲染包与实际回环桥。未逐个实测操作系统输入法或独立安装包窗口。智能体编辑通过已领取运行的 API 令牌验证，使用测试执行端。真实进程测试另验证了票据续签、过期断开和来源受服务端约束的在线身份。

### 完整门禁

最终在 `6ba98ee` 的代码上执行 `env -u NO_COLOR BATON_E2E_SERVER_PORT=28119 BATON_E2E_WEB_PORT=23039 make check`，退出码 0。Go 使用 `GOFLAGS=-p=1`。每次端到端运行前检查端口空闲，使用单个 Playwright worker。协作套接字和内部接口分别使用 28121 和 28122。

| 检查 | 结果 |
| --- | --- |
| Go race | 37 个含测试的包通过，另有 17 个包无测试 |
| TypeScript 与 ESLint | 分别 7/7 个工作区任务通过，根目录 e2e 类型与 lint 检查通过 |
| 架构规则与假 CLI | 202/202、7/7 |
| 工作区测试 | 2,153 通过，分别为 core 1,181、views 910、editor 27、desktop 22、web 6、collab 7 |
| Go/Node 真实进程 | 单独以无缓存 `TestLiveDocumentProcesses` 验证 20/20，耗时 49.97 秒；普通 collab 单元入口跳过了这 20 项 |
| 生产构建 | Web、Desktop 和 collab 全部通过（3/3） |
| Playwright | 108/108，含 93 条既有回归和 15 条新增用例。单 worker 用时 5.6 分钟，无重试 |
| 二期编辑器性能用例 | 200,251 B 文档打开 828 ms，输入 14 ms |

完整门禁共跑六轮。第一轮 106/108，旧纪元测试错误地延迟了新连接的握手，另有既有 Phase 4 演练等待假执行端超时。修正旧纪元测试后第二轮 108/108。加强作者栏和预览等断言后，第三轮 107/108，唯一失败为既有 Phase 5 演练清理进程组时 macOS 返回 EPERM；现按进程组状态验证其确已退出。第四轮 107/108，既有拖拽用例的验证码请求在登录前置步骤超过 5 秒。第五轮 107/108，既有单次运行引擎测试等待评论提交对话框关闭超过 5 秒。后两次失败都发生在按钮仍处于提交中的等待阶段，保留原超时并串行重跑。第六轮上述用例与其余全部用例通过。

开发期间的定向测试还暴露过标题与正文版本竞态、检查点文字恢复重复、模拟停机时的进程清理错误，以及连续超长单词的打开时间。标题和恢复逻辑分别有独立回归测试。最初的开发模式前端因同检出目录的既有 Next dev 锁未能启动，后续所有浏览器结果均使用隔离端口上的生产构建。

测试数据库仅使用 127.0.0.1:55300 上的专用 PostgreSQL 17 容器 `baton-collab-p3-browser`。门禁结束后已验证容器及其匿名卷均删除，28119、23039、28121、28122、55300 均无监听，本次生产构建、测试日志和临时二进制均已清理。
