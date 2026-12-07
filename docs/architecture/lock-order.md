# 行锁顺序

改任何会加行锁的事务前先读这份文档。改了某个操作的加锁序列，在同一次改动里更新对应的条目。

表之间的顺序以 `server/internal/testutil/lockorder.go` 的 `lockRanks` 为准，这里的第一条和它保持一致。用数据库的测试会检查表一级的顺序、同级互斥表不同时加锁、`members` 只在任何有序表之前加锁。同一张表内的行顺序、同表重复加锁、同一事务刚 `INSERT` 的表随后 `UPDATE` / `DELETE`，测试查不到，靠这份文档和代码评审。

## 总顺序和通用规则

- 同一个事务内按以下顺序获取行锁：`workspaces (1)` → `im_binding_codes (1.1, channel_id/sender_id asc)` → `im_sender_bindings (1.2, id asc)` → `message_issue_drafts (1.5, id asc)` → `issue_statuses (2, key asc)` → `workflows (3, id asc)` → `project_folders (3.5, id asc)` → `projects (4, id asc)` → `issue_properties (4.5, id asc)` → `issues (5a, id asc) / chats (5b, id asc)` → `labels (6, id asc)` → `comments (7, root, replies id asc)` → `attachments (8, id asc)` → `runtimes (9, id asc)` → `squads (10, id asc)` → `agents (11, id asc)` → `skills (12a, id asc) / mcp_servers (12b, id asc) / plugins (12c, id asc)` → `runs (13, id asc)` → `run_inputs (14, id asc)` → `peer_asks (15, id asc)` → `mcp_personal_connections (16, id asc)` → `plugin_data (17, id asc)`。
- 取得后序锁后不得回头取得前序锁。`issues (5a)` 与 `chats (5b)` 互斥，每个运行和运行令牌只能绑定其中一种范围，由数据库 CHECK 保证。校验小队及其队长、成员时，先按 ID 升序锁定所有涉及的小队，再按 ID 升序锁定所有涉及的智能体。

## 各操作的加锁序列

- 插件数据写入和删除依次锁定可选项目（共享）、插件、可选的令牌所属运行（共享），然后更新或删除数据键。替换插件页面锁定插件后写入 `baton-ui.json` 文件和插件行。绑定变更和解绑持有同一插件的共享锁。插件卸载锁定插件后按 ID 升序清理数据，项目删除在项目锁内按 ID 升序清理该项目的数据。
- `Account.UpdateProfile` 只更新当前成员的 `users` 行。首次记录界面语言时，在同一次更新中检查该字段是否为空。
- `Account.SendCode` 在验证码签发的邮箱级咨询锁内无行锁读取收件人界面语言，然后更新验证码。邮件在事务提交后发送。收件箱通知无锁读取收件人界面语言，之后沿用现有写入流程。
- `account_deletion_codes` 只在持有该账号 `users` 行锁（`FOR UPDATE`）时读写。`Account.SendAccountDeletionCode` 先无锁读取注销预检，再锁 `users` 行并写入验证码，邮件在提交后发送。
- `Account.DeleteAccount` 按 `users → account_deletion_codes → members（本账号在活跃工作区的成员行，id asc）→ workspaces (id asc)` 加锁，并在锁内重新计算注销计划。验证码不对时只提交尝试次数；出现唯一所有者阻断，或要删除的工作区与请求确认的不一致时整体回滚，验证码仍可使用。之后在已持有的 `workspaces` 锁上软删除确认的工作区；对要退出的工作区，复用下述成员离开事务，并删除该账号的共享保存视图。事务在整个退出工作区集合上按表和 ID 加锁。最后把 `users` 行改为墓碑，并删除该账号的会话、访问令牌、单点登录绑定和注销验证码。提交后关闭被删除工作区的网页和执行端连接，以及该账号在退出工作区中的连接。

- 工作区删除先锁定操作者的 `members` 行，在锁内确认是所有者，再按 `members → workspaces` 锁定活跃工作区并写入 `deleted_at`。提交后关闭该工作区的网页和执行端连接。执行端会按现有的权限撤销逻辑停止运行。
- 工作区清理只处理已软删除的 ID。后台启动时恢复清理，之后每分钟重试；等待当前进程已经授权的工作区写请求结束后再开始。附件批次按 ID 锁定 `attachments` 并在同一事务写入 `attachment_file_deletions` 后移除附件。每个有序表和 `members` 各占独立事务，按 `id` 升序分批，`issue_statuses` 按 `key`，评论先锁根评论。其余表按业务范围分事务，并按主键升序分批。消息去重记录在对应渠道之前分批清理。最后单独删除 `workspaces` 的删除标记行。`attachment_file_deletions` 是持久出箱，文件清理器在提交后独立消费。
- 创建、撤销、接受和拒绝工作区邀请均按 `members (id asc) → workspaces (FOR SHARE)` 加锁。创建时在成员锁内校验管理员、收件人的当前角色和同邮箱待处理邀请，访客邀请还按 ID 升序以 `FOR SHARE` 锁定所选项目。撤销只更新目标邀请。
- 通过令牌或个人邀请 ID 响应时，先查询所属工作区，再按上述顺序取得锁，随后按 ID 升序以 `FOR UPDATE` 锁定 `workspace_invites`。若接受方在扫描成员行等待期间刚入组，先回滚，再从成员锁开始按 ID 顺序重试。接受时同时锁定同工作区、同邮箱仍待处理的邀请，在锁内复核状态、邮箱和成员身份。新增正式成员或提升访客时，在同一事务结清其他邀请。接受访客邀请随后按 ID 升序以 `FOR SHARE` 锁定仍存在的 `projects` 并合并 `project_members`。拒绝只锁定目标邀请。成员访问变更及工作区和个人实时通知均在提交后发出。
- 机器人绑定和发送锁定对应成员（已有绑定时）和活跃工作区。兑换按 `members → workspaces → im_binding_codes → agents` 校验发送者，把绑定码标为已用并插入绑定。绑定页预览只读，不加锁。解绑与渠道删除持有工作区写锁，后者依次清理绑定码与绑定。成员离开在原工作区锁内依次按 ID 升序清理自己的绑定和任务草稿，并清除对应收件箱通知。普通消息在聊天发送事务内重新锁定成员和工作区并领取入站事件，再按原聊天顺序入队。
- 确认聊天命令草稿按 `members → workspaces → message_issue_drafts → 新建任务原有锁序` 执行。在同一事务写入任务和草稿结果，随后更新本人对应的收件箱通知（`inbox_items` 不在排序表中，只在草稿之后更新）。放弃只锁本人草稿，读取过期草稿时仅更新仍待确认的记录；两者都在同一事务内更新收件箱通知。草稿及个人收件箱通知一起插入。平台回复均在提交后发送。
- 替换访客可访问的项目（`PUT /api/members/{user_id}/projects`）沿用同一顺序：在 `members` 锁内确认操作者是所有者或管理员、目标是访客，锁定项目后删除不在新列表中的 `project_members` 行并补齐新行。关联拉取请求、记录自动驾驶执行结果、写入即时通讯去重记录和线程会话前先以 `FOR SHARE` 锁定活跃工作区。独立创建聊天、初始化实时文档快照、协同服务保存文档时，也先确认并共享锁定活跃工作区。
- 创建快捷操作或自动驾驶先以 `FOR SHARE` 锁创建者的 `members` 行，再校验并锁定目标智能体，随后写入新记录。自动驾驶创建任务时在已有的任务创建工作区锁内复核创建者仍是工作区成员，使离开前取出的调度候选也遵守成员离开后的状态。
- 仅运行模式的自动驾驶（`execution_mode = 'run_only'`）触发时，按 `workspaces (FOR SHARE) → autopilots (FOR UPDATE) → chats (检查并复用既有 run_chat_id 时) → agents (FOR UPDATE)` 加锁，再写入或推进该专属对话的轮次、插入运行与自动驾驶执行记录并更新已锁定的 `autopilots.run_chat_id`。新建专属对话时仅更新同一事务内刚插入的 `chats` 行。对话删除不锁定 `autopilots`，下次触发发现 `run_chat_id` 不存在或已归档时重新创建专属对话。

- 创建项目按 `workspaces → workflows`（指定文件夹时再 `FOR SHARE` 锁定 `project_folders`）加锁。在工作区锁内确定项目要绑定的工作流 ID，使省略工作流的创建请求与切换默认工作流串行执行。
- 项目文件夹（`project_folders`）的创建按 `workspaces` 加锁，更新按 `workspaces → project_folders` 加锁，整组排序按 `workspaces → project_folders (id asc)` 锁定本工作区全部文件夹后一次更新位置，删除按 `workspaces → project_folders → projects (id asc)` 加锁并在同一事务内把该文件夹下所有项目的 `folder_id` 清空为 `NULL` 后再删除文件夹。更改项目所属文件夹（`Project.Update` 携带 `folder_id`）按 `workspaces → project_folders (目标非空时 FOR SHARE) → projects` 加锁，使移动项目与删除文件夹串行化。
- 归档或恢复项目按 `workspaces → projects` 加锁，与创建任务、移入项目串行化；归档在同一事务内暂停该项目的活跃 `autopilots`，写入 `project_activities` 与订阅者 `inbox_items`。删除项目在已持有的 `workspaces → projects` 锁内同步清理 `project_subscribers` 与 `project_activities`。移除项目成员先锁 `projects`，在同一行锁内校验管理权限及目标是否仍为项目负责人，然后删除成员关系。
- 成员离开（管理员移除、自行退出、账号注销退出）按 `members → workspaces → im_sender_bindings → message_issue_drafts → workflows → issues → runtimes → squads → agents → runs → run_inputs` 前进，最后按 ID 升序取消待触发的 `wakeups`。每张表先跨所有涉及工作区按 ID 升序锁定。在成员锁内删除离开者的 `agent_shared_members` 授权，再取得工作区锁。工作区锁内清理个人视图、快捷操作、置顶、项目授权与订阅，暂停自动驾驶。锁定工作流后转移步骤处理者；以一次有序扫描锁定责任人或验收人受影响的任务，再转移待验收轮次并清除旧处理租约。锁定运行时后推进代次、标记离线并清除共享关系。锁定小队后删除人类席位；队长只允许智能体。锁定智能体后归档离开者的私有智能体，清理其他智能体对离开者机器的主绑定和备用路由，保留其他成员的私有智能体。私有智能体只通知创建者，指定成员可见的智能体用无锁查询读取仍有权限的受众。待取消的运行及待失败的输入各只做一次有序加锁。读取对话受众无需加锁；浏览器和执行端连接在提交后关闭，随后发布资源变更。管理员移除和自行退出在取得 `members` 锁之前先以 `FOR NO KEY UPDATE` 锁定离开者的 `users` 行，使同一账号的两次离开对「是否还剩成员身份」得出一致结论（账号注销已先锁 `users` 行）。事务末尾无锁查询该账号在活跃工作区的剩余成员身份；一个都不剩时，在同一事务里撤销该账号全部 `user_sessions` 和 `access_tokens`，删除其在离开工作区中未使用的 `daemon_setup_tokens`（这三张表不在排序表中），提交后关闭该账号的全部网页和执行端连接。
- 让成员在所有设备退出（`POST /api/members/{user_id}/sign-out`）按 ID 升序以 `FOR NO KEY UPDATE` 锁定目标和操作者在目标所属的每个活跃工作区中的 `members` 行，在锁内核对操作者在每个工作区都是所有者或管理员、目标的角色都不高于操作者，然后撤销目标账号的全部会话和个人令牌，删除其在这些工作区中未使用的执行端配置令牌。这一锁与配置令牌兑换的成员共享锁冲突，兑换因此不会在撤销之后再签发令牌。不取得任何有序表的锁。
- 更改任务的状态、所属项目或父任务（`parent_id`）、更改项目选用的工作流、更改工作流的步骤，以及每次创建任务，都先锁 `workspaces` 行。进入或离开小队指派也先锁工作区。工作流绑定的队长重派子任务时也先锁工作区，以便校验父任务步骤。若先锁了任务才发现原负责人是小队，回滚后从工作区锁重新开始。只编辑任务普通字段时，先锁该任务行。描述附件的绑定、替换或删除先于小队和智能体锁，单独替换或删除附件时无需锁工作区。创建任务可以不锁它引用的父任务行或项目行，因为删除任务和删除项目都先锁工作区行。任何新增的任务删除、项目删除或重设父任务路径都必须先锁工作区行。
- 创建或更新任务时，先取得任务锁（创建任务时是工作区锁及随后的状态、工作流、项目锁），再按 ID 升序用 `FOR SHARE` 锁定请求的标签（`labels`），然后才绑定附件、锁定小队和智能体，并在持有标签锁时写入 `issue_labels`。创建任务时，要复制的对话附件和要绑定到描述的上传附件在同一条语句中按 ID 升序锁定，插入任务后再绑定这些已锁定的附件。删除标签先删除 `labels` 行，再在同一事务中删除该标签的 `issue_labels` 行，全程不锁任务行。批量移除指定标签时，在任务锁下直接删除该任务对应的 `issue_labels` 行，不锁 `labels` 行；同一请求的新增标签仍先按上述顺序共享锁定。批量设置或清空父任务和日期逐个任务沿用单个任务更新的加锁序列。
- 校验新增或变更的任务负责人和工作流交接人时，完成所有前序锁（含 `bindAttachments` 取得的附件锁）后，按顺序用 `FOR SHARE` 锁定小队和智能体。工作流创建和更新在 `prepareSteps (2)` 及项目与任务的映射变更（`4 → 5a`）之后才取得交接人锁。
- `Status.Create` 先锁 `workspaces`，再插入 `issue_statuses`。`Status.Reorder` 和 `Status.Archive` 按 `workspaces → issue_statuses` 加锁。归档在锁内查询任务和工作流的状态引用。
- 关闭任务或重派原负责人为智能体的任务时，在小队和智能体之后按 ID 升序一并锁定来源运行和受影响的排队运行。取消这些排队运行后，按 ID 升序处理其待交付的运行输入。
- 任务移入 `done` 或 `closed` 类状态时，记录动态的同一事务按 ID 升序锁定操作成员本人在该任务上仍未归档的 `inbox_items`（成员的自动归档设置允许时）以及该任务的运行失败通知并归档；移入 `in_review` 时只归档运行失败通知（`inbox_items` 不在排序表中；这些状态变更都已先锁工作区，同一任务的自动归档因此串行）。成员直接让智能体运行入队时，入队所在事务在已有锁之后按 ID 升序锁定并归档这名成员在该任务上的通知。验收有结论（通过、退回或取消）时，决定所在事务在已有锁之后按 ID 升序锁定并归档这一轮验收对应的验收请求通知。
- 收件箱的单条操作（已读、未读、归档、移回、稍后提醒、立即恢复）在一个语句里按 ID 升序锁定本人在该任务、该分组内的通知后更新（标为未读只锁最新一条），不取其他锁。「全部归档」同样只按 ID 升序锁定本人列出的行及同任务同分组的通知。新通知写入任务时（包括项目订阅通知所在的事务），同一事务在插入后按 ID 升序锁定本人在该任务上仍在稍后提醒中的通知：提前唤醒时把它们移回收件箱并标记新插入的这一条，否则只更新新插入的这一条；带交付来源的通知仍先锁 `members`。最后一个前置任务完成后，依赖检查在独立语句里按 ID 升序锁定并唤醒依赖任务上的稍后提醒通知。
- 状态变更在已持有任务锁时写入手动暂缓标记。`Issue.StartDeferred` 按 `workspaces → issues → squads → agents → runs` 锁定，校验任务和负责人后，在同一事务消费暂缓并入队或标记等待前置。
- `Comment.Create` 先用 `LockIssueForWrite` 取得任务的 `FOR UPDATE` 锁，以锁定后读取的状态、负责人和项目为准。随后锁定评论根与回复并绑定附件，再锁定所有相关小队和智能体。会修改队列的接收者一开始就用 `FOR UPDATE`，只读校验用 `FOR SHARE`。把来访令牌对应的运行与所有接收者的活跃及排队运行合并，按 ID 升序加锁，在已持有的运行锁下重新校验令牌。随后按 ID 升序处理 `run_inputs`，使用已锁定的行处理排队、取消及合并。
- 指定 `steer_agent_id` 时，`Comment.Create` 锁任务后用无锁查询解析可见的智能体并补齐提及，再在已有的运行锁下决定引导或排队。评论列表在只读事务中查询接收者与确认时间。
- 任务属性定义（`issue_properties`）的创建、更新、排序、归档和恢复都按 `workspaces (FOR UPDATE) → issue_properties (id asc)` 加锁。在工作区锁内统计启用中的属性（上限 20 个）并计算排序位置；排序按 ID 升序锁定全部启用中的属性后写入新位置；恢复在锁内重新检查上限和同名冲突。
- 设置或清除任务属性值（`Issue.SetPropertyValue`）不锁工作区：无锁解析任务并校验可见性后，按 `issue_properties (FOR SHARE) → issues (FOR UPDATE) → agents (FOR SHARE, id asc，值引用智能体时) → runs (FOR SHARE，使用运行令牌时)` 加锁，与归档和修改选项串行化。值引用的成员用无锁查询校验，因为有序表之后不得再锁 `members`。写入只用 `jsonb_set` 或 `-` 改动该属性的键，同一任务不同属性的并发写入互不覆盖。
- `Comment.Pin` 先用 `FOR UPDATE` 锁任务行，再锁评论行，在任务锁内统计该任务的置顶评论数后写入，使并发置顶不会超过上限。取消置顶走同一顺序。删除评论在已持有的评论锁内清除置顶。
- `Issue.ToggleReaction` 与 `Issue.RemoveReaction` 先用 `FOR UPDATE` 锁目标任务行，使用运行令牌时再以 `FOR SHARE` 锁来源 `runs` 行校验令牌，随后写入或删除 `issue_reactions`。任务删除在已有事务内清理 `issue_reactions`。
- `Issue.SetSubscribed` 先以 `FOR SHARE` 锁本人 `members` 行。`Issue.ManageSubscriber` 按 `workspaces (FOR SHARE) → issues (FOR SHARE)` 加锁，使用接力官运行令牌时再以 `FOR SHARE` 锁来源 `runs` 行校验令牌，在锁内校验操作者权限及目标成员可见性后写入或删除 `issue_subscribers`。
- 运行令牌编辑任务标题、描述或描述附件时，`Issue.Update` 先锁目标任务，带描述附件时再按 ID 升序锁定附件，最后用 `FOR SHARE` 锁来源运行并重新校验令牌。`Issue.EditDescription` 先锁目标任务，再用 `FOR SHARE` 锁来源运行并重新校验令牌。两条路径都无需工作区锁。
- 任务描述有实时会话时，`PATCH /api/issues/{id}`（含描述或描述附件）和 `Issue.EditDescription` 先经协同服务把会话中待保存的输入落库，再在回调中按原有顺序执行写入，自身不另加锁。协同服务保存描述（`Issue.SaveLiveDescription`）按 `workspaces (FOR SHARE) → issues → attachments (id asc)` 加锁：锁定任务后按 `description_revision` 校验基线，绑定新引用且由会话写入者上传的附件，再在同一事务内更新或续延描述动态并写入 `issue_collab_states`。初始化描述协同快照（`Issue.CollabSnapshot`）只锁 `workspaces (FOR SHARE)`，不锁任务。删除任务时在同一事务内删除其 `issue_collab_states` 行。运行令牌删除自己创建的任务时，在 `Issue.Delete` 取消目标任务运行（`runs` 序 13）之后、清理 `run_inputs` 之前用 `FOR SHARE` 校验来源运行令牌。
- 默认回复所需的来源运行和启动评论输入在锁定任务后、锁定评论根前无锁读取。评论实际投递给智能体时，可在已持有的任务锁下消费手动暂缓。令牌仍在来源运行锁下校验。`Comment.PreviewRouting` 在 `REPEATABLE READ READ ONLY` 中以无行锁查询读取路由所需的数据。
- 普通改派与小队归档的 `assignee_changed` 动态在原事务内写入双方的名称快照。名称查询按工作区读取成员、小队和智能体，使用普通快照读。
- `Squad.Archive` 按 `workspaces → workflows → issues → squads → agents → runs` 加锁，在同一事务中转移任务和工作流步骤并处理排队运行。`Squad.Create` 及带成员列表的 `Squad.Update` 先取 `workspaces (FOR SHARE)`，使席位写入与离开事务串行。`Squad.Update` 在持有小队和智能体锁时处理受影响的排队运行。
- `Agent.EnsureChiefOfStaff` 与智能体页面的管理员启用接口（`POST /api/agents/chief-of-staff`）均先锁 `workspaces`。新建时用 `FOR SHARE` 锁定所选运行时后插入智能体。恢复时锁定原智能体并在锁内复核归档状态。活跃名称冲突会回滚事务，从工作区锁重新选择名称。
- `Agent.Archive` 按 `agents → runs → run_inputs → wakeups` 加锁，在同一事务内清理该智能体的 `chat_pinned_agents`，取消未完成的任务和聊天运行，撤销令牌，将待处理输入标为 `failed`（`failure_reason = 'agent_archived'`），并按 ID 升序取消待触发的唤醒。归档过程中不回锁任务、聊天或小队，也不触发聊天补发或小队失败升级。
- 创建私有智能体、更新为私有或由成员发起恢复时先以 `FOR SHARE` 锁请求者的 `members` 行。`Agent.Create` 与 `Agent.Update` 用 `FOR SHARE` 锁定引用的运行时（主运行时与备用路由，id asc）后，无锁读取运行时所有者的 `members` 行与 `runtime_shared_members`，校验所有者仍在工作区且请求者可以使用新绑定的运行时；`Agent.Update` 在锁定智能体后比较，原本已绑定的运行时不再校验。共享设置的修改用 `FOR UPDATE` 锁运行时，与这一校验串行。
- 创建或更新智能体共享名单时，先对请求中的成员行按 `id` 升序加 `FOR SHARE` 锁，与成员退出的清理串行。随后按操作需要锁工作区、运行时、智能体，在已持有的智能体锁内无锁读取 `members` 及 `agent_shared_members`，校验成员资格并替换名单。清空名单无需锁原名单中的成员行。切换为私有时仍先锁请求者的成员行。
- `Agent.Update` 在智能体写锁内校验当前权限。收紧可见性前无锁读取共享绑定、暂缓任务和未结束运行。可见性或名单变化时，在同一事务中移除所有失去访问权限的 `chat_pinned_agents`。对话创建先锁智能体校验访问权限。把既有对话设为工作区共享时按 `chats → agents` 加锁并校验可见性。
- 更新快捷操作或自动驾驶先锁快捷操作或自动驾驶行，再锁目标智能体，与收紧智能体可见性串行。
- 智能体提示词历史（`agent_prompt_revisions`）只插入、不加行锁，不在 `lockRanks` 中。`Agent.Create`、接力官的新建（工作区创建与 `Agent.EnsureChiefOfStaff`）在插入智能体的事务内写入第 1 版。`Agent.Update` 与 `Agent.RollbackPrompt` 在已持有的 `agents (FOR UPDATE)` 锁内比较描述、指令和推荐开场的哈希，有变化才追加一版，版本号取锁内已有最大值加一；从未记录过的智能体先写入改前内容作为基线。
- 技能版本历史（`skill_revisions`）同样只插入、不加行锁。新建技能和以新名称导入在插入技能行的事务内写入第 1 版。`Skill.Update`、`PutFile`、`DeleteFile`、覆盖导入、`RefreshFromGitHub` 和 `Skill.Rollback` 在已持有的 `skills (FOR UPDATE)` 锁内读取附带文件、比较哈希并追加一版；回滚时无锁按名称查询其他技能，名称已被占用则保留当前名称。删除技能在同一事务删除其 `skill_revisions`。
- `Run.Claim` 按 `workspaces (FOR SHARE) → runtimes → agents → runs` 加锁，不锁任务、聊天或小队。小队更新和归档负责处理受影响的排队运行，执行包在 `RepeatableRead` 下重新校验小队及成员资格。`Run.StartRun`、`HeartbeatRun`、`AppendEvents`、`ReportUsage` 和 `PutSession` 按 `runtimes → runs` 加锁。
- `Run.PurgeTranscript`（`POST /api/runs/{id}/purge-transcript`）先无锁读取运行属于任务还是对话，再用 `FOR UPDATE` 只锁这一行 `runs`：对话运行在同一语句中按请求者校验对话可见性，不锁 `chats` 行。在锁内确认运行已结束后删除它的 `run_events` 并写入清除标记，不锁任务、智能体或运行时。执行端只能向进行中的运行写入事件，已结束的运行不会回到进行中，所以清除之后不会再有新事件。
- 执行端上报工作目录等待时按 `runtimes → runs` 加锁，并在锁内校验连接代次。执行端更换代次时，注册事务按 `workspaces → runtimes → runs (id asc)` 清除旧代次的等待标记。注册在工作区锁内重新确认机器所有者的成员资格。机器上新出现的 CLI 运行时，在已持有的同机器运行时锁内沿用 id 最小的那条运行时的显示名称、共享方式与 `runtime_shared_members`。
- 重命名机器（`PATCH /api/runtimes/{id}`）和修改共享设置（`PUT /api/runtimes/{id}/sharing`）按 `workspaces (FOR SHARE) → runtimes (FOR UPDATE，同一机器的全部运行时，id asc)` 加锁。工作区共享锁让注册事务不能在此期间给这台机器新增运行时。共享设置在运行时锁之后无锁查询 `members` 校验成员（有序表之后不得再锁 `members`），再替换这些运行时的 `runtime_shared_members`。
- `Runtime.Delete`（`DELETE /api/runtimes/{id}`）按 `runtimes → agents → runs` 加锁：先用 `FOR UPDATE` 锁定运行时行并在锁内重新判断在线状态，再按 ID 升序锁定绑定它的所有智能体（含已归档），最后检查并清理运行的 `runtime_id`，并在同一事务删除该运行时的 `runtime_shared_members`。仍在线或存在已认领、运行中的运行时拒绝删除。不锁任务、聊天或小队。
- `Run.AckRunInput` 先无锁读取运行的不可变范围。聊天输入确认为 `failed` 时，按 `chats → runtimes → agents → runs → run_inputs` 加锁并重新校验。其他确认按 `runtimes → runs → run_inputs` 加锁。
- `Run.FinishRun` 与 `RunSweeper` 共用按范围处理的终结逻辑。任务运行按 `workspaces → issue_statuses (todo) → issues → runtimes → squads → agents → runs → run_inputs` 加锁。若可能重排 `todo` 列，按 ID 将该列任务纳入任务锁集合。存在小队时锁定小队，并将失败智能体和小队队长纳入智能体锁集合。聊天运行按 `chats → runtimes → agents → runs → run_inputs` 加锁。已记录待完成状态（`runs.pending_completion_status_key`）的任务运行在终结事务提交后单独开启结算事务（启动恢复和 `RunSweeper` 定时清扫沿用同一路径），按任务移动顺序重新加锁校验并原子清空该标记；当前工作流没有可承载自动验收的步骤时，按 `workspaces → issues → squads → agents → runs` 锁定校验并清空标记，在同一事务内写入成员收件箱提醒。
- 聊天发送、停止和删除在 `chats` 之后按 ID 锁定附件，再按 `agents (发送时) → runs → run_inputs` 加锁。停止接口在取得运行锁后检查排队状态，编辑或删除都在同一事务撤回该消息，只有编辑写入草稿恢复。撤回消息时在同一事务恢复附件为草稿或释放文件。归档和恢复按 `chats → runs` 加锁。聊天归档与删除在相关运行之后按 ID 升序锁定关联的 `wakeups` 行。归档在事务内取消待触发的唤醒。删除在同一事务中释放该对话的消息和草稿附件、清理从属数据并记录取消目标和所有者，提交后通知执行端和所有者。
- 聊天发送在持有 `chats` 锁时校验技能选择和追加模式。带技能的消息在排队时把选择写入该轮运行的触发上下文。
- 成员创建唤醒先取创建者的 `members (FOR SHARE)`，之后按投递目标（`issues` 或 `chats`）→ 接收智能体 → 来源 `runs`（使用运行令牌时）加锁。创建同条件的对话规则时，在对话锁内无锁查询匹配规则，再更新该 `wakeups` 行。编辑与重试按投递目标 → 来源 `runs`（使用运行令牌时）→ `wakeups` 加锁，重试在对话锁内无锁查询是否已有相同条件。取消和删除锁定投递目标后，把来源运行与要撤回的排队运行合并按 ID 升序加锁，再按 ID 升序更新待交付的 `run_inputs`，最后锁定规则。派发先无锁读取候选，再按活跃工作区（`FOR SHARE`）→ 投递目标 → 接收智能体 → 来源 `runs`（使用运行令牌立即唤醒时）→ 单条 `wakeups` 加锁。派发时对被观察对象和创建者权限的查询不加行锁。评论完成既有排队和引导流程后，按规则 ID 顺序更新合并的 `wakeups`，为已有运行追加唤醒输入。静默签到（`Wakeup.Checkin`）按 `runs → wakeups` 加锁并校验运行令牌。任务删除持有任务锁时按 ID 升序清理对应唤醒。
- 成员从私聊发布任务时，在已有的工作区与状态锁之后锁定来源对话，再按 `labels → attachments → squads → agents` 加锁。接力官建任务时在校验运行令牌前锁定所引用的附件。来源附件与新任务的附件使用各自的 ID，旧记录在事务提交前始终持有锁。来源消息的回执和新任务在同一事务中提交，公开任务事件只携带任务字段。
- 聊天标读和置顶按 `chats → chat_user_states` 加锁。标读在持有聊天锁时读取指定的已提交回复。删除聊天在清理关联唤醒后移除该聊天的成员状态。
- 辅助模型返回标题后，用单条条件更新锁定 `chats` 行。保存追问按 `chats → chat_messages` 加锁，手动刷新在聊天锁内确认回复仍是最新一轮。模型调用在事务之外。
- 委托建任务先无锁验证所选项目，再沿用新私聊的创建与首轮入队事务。委托运行建任务时先锁工作区，复核项目可见性后走任务创建锁序，最后锁来源运行并检查令牌。代关注与任务同时写入。
- 人工验收沿用任务移动的工作区锁，轮次、交付快照、决定与交接在同一事务内写入。流程批量变更也要校验未决轮次，使失效的审批留在历史中。任务删除时同时清理审核轮次。交付验收人使用无锁成员查询。工作区收紧顶层任务自行完成规则（`agent_issue_completion`）时，在工作区写锁内、取得 `issue_statuses` 与 `issues` 锁之前无锁读取最近结束运行的证据和运行链发起成员，决定直达目标状态、转入 `in_review` 还是在 `checked` 档位下由当前工作运行暂存完成请求（随后按 `issue_statuses → issues → squads → agents → runs` 校验权限并写入 `runs.pending_completion_status_key`，后续移往非 `done` 状态时按同一顺序清空），使状态和列邻居各只加锁一次。将草稿 PR 标为可评审时，先在工作区锁内认领轮次并提交，再调用执行端，最后重新取得工作区锁核对认领标识和 PR 集合。执行端在验收中只读本机目录和引用。
- 已在验收步骤的任务重新提交交付时，沿用任务移动的工作区锁和任务锁，再锁来源运行校验令牌，最后取消旧轮次并写入新轮次。交付评论使用无行锁查询。
- 任务删除钩子按 `comments → attachments → runs → run_inputs → pins` 执行，并删除任务的小队交接记录。删除时在事务内收集待取消的运行 ID，提交后通知执行端。
- 创建、增删任务依赖先锁 `workspaces`。依赖编辑在工作区锁内校验权限和依赖图，先锁等待方任务，使用运行令牌写入时最后锁来源 `runs` 行并重新校验令牌。任务删除在同一事务清理两端的依赖。状态变更、删除及解除依赖提交后检查暂缓启动，按等待方任务 ID 升序逐个开启事务，按 `workspaces → issues → squads → agents → runs` 加锁，重新校验条件后消费暂缓标记并入队。运行清扫按同一顺序补做。
- 删除事务内运行的 `OnIssueDeleted`、`OnProjectDeleted` 钩子只能在同一个事务内执行数据库操作。评论事务内运行的 `CommentHooks.BindAttachments`、`CommentHooks.OnDeleted` 钩子也只能在同一个事务内执行数据库操作。
- 写入置顶时先锁定请求者在该工作区的成员行（`members`）。创建置顶时，在写入 `pins` 前再用 `FOR SHARE` 锁定唯一一行目标（任务或项目）；访客随后无行锁核对目标所在项目对自己可见。已经取得顺序 1–12 中任何行锁的代码路径，不得再锁定 `members` 行。最后才锁定 `pins` 行。删除钩子移除置顶时不锁定 `members` 行。
- 写入对话置顶智能体（`chat_pinned_agents`）沿用同一规则：先锁请求者的 `members` 行；新增置顶时再用 `FOR SHARE` 锁定目标 `agents` 行校验活跃与可见性，统计上限（8 位）后写入；取消置顶与重排在 `members` 锁内直接操作 `chat_pinned_agents`。归档智能体、收紧可见性或移除指定成员时在已持有的 `agents` 锁内清理 `chat_pinned_agents`，不回锁 `members`。
- 创建保存视图（`issue_views`）时先锁定请求者的成员行（`members`），项目页视图随后用 `FOR SHARE` 锁定该项目行，再统计数量并写入。这条路径和置顶一样，不得在已取得顺序 1–12 中任何行锁之后再锁 `members`。更新视图先取创建者的 `members (FOR SHARE)`，校验筛选条件后锁定视图行，使已保留的共享视图不能在创建者离开后被迟到的更新重新改为私有。项目删除钩子在删除事务内移除该项目的视图，不锁 `members` 行。
- 文档目录（`doc_folders`）的创建、更新、移动和软删除，以及文档（`docs`）的创建、移动和删除，均先锁 `workspaces` 行。目录删除按 `workspaces → doc_folders → docs` 顺序执行，校验删除权限时无行锁读取创建智能体，在同一事务内将直接子目录和直接归属该目录的文档提升至被删目录的父级（或根目录）后再软删除该目录。文档删除按 `workspaces → docs → chats (id asc) → runs (id asc) → run_inputs (id asc)` 顺序执行：校验权限时无行锁读取创建智能体，提升子文档至父文档（或原目录），锁定并解绑文档讨论对话，取消未完成的讨论运行并终结其待处理输入，随后删除评论、版本、协同状态、附件授权和文档本身，提交后通知执行端。
- 删除文档根评论按 `docs → chats (id asc) → runs (id asc) → run_inputs (id asc)` 顺序执行，锁定并解绑该评论线程关联的讨论对话，取消未完成的讨论运行并终结其待处理输入，再删除回复和根评论，提交后通知执行端。删除回复评论不触碰讨论对话与运行。
- 停止文档讨论的运行沿用 `chats → attachments → runs → run_inputs` 顺序。锁定载体对话时校验当前文档可见性，锁定运行后确认请求者是发起成员。讨论运行修改文档时按 `docs → attachments → runs (FOR SHARE)` 加锁，在来源运行锁下校验令牌，再写入正文及历史。更新所属项目时沿用前置工作区锁。

- MCP 凭据写入按 `workspaces → agents（智能体私有配置）→ mcp_servers 或 agent_private_mcp_servers` 加锁。工作区数据密钥轮换先锁工作区和智能体，再按 ID 升序锁工作区 MCP 服务、智能体私有 MCP 服务，在同一事务重加密。

- 个人应用授权和回调按 `members → mcp_servers → mcp_oauth_states → mcp_personal_connections` 核对身份并写入；连接、断开和改机器选项最后更新这个应用的个人授予（`agent_mcp_servers`），让运行中的智能体结束后不保留旧凭据的进程。授权成功后在同一事务里归档这个应用已被这次连接解决的重连通知（`inbox_items` 不在排序表中，只在这些锁之后更新）。个人令牌刷新也先锁成员，再锁应用，成员离开时不会被正在进行的刷新重建连接。团队令牌刷新和移除先锁应用；刷新失败在同一个事务里记下应用或个人连接的状态。成员在授权页取消时按 `mcp_servers → mcp_oauth_states` 删除这次授权的状态。轮换在 MCP 配置之后按 ID 锁个人连接。成员退出和账号注销在运行清理之后，对全部涉及工作区按连接 ID 升序删除个人凭据。
