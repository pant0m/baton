# 用 OIDC 单点登录（以 Keycloak 为例）

[English](sso-keycloak.md)

本指南面向自托管 Baton 的管理员，介绍如何让成员通过公司的身份提供商登录。以 Keycloak 为例，其他 OpenID Connect 提供商按文中说明同样适用。示例中 Baton 的地址（`BATON_APP_URL`）是 `https://baton.example.com`，Keycloak 的 realm 是 `https://sso.example.com/realms/corp`。

## Baton 如何使用身份提供商

- Baton 使用带 PKCE（S256）的授权码流程和机密客户端，申请 `openid email profile` 三个 scope，从提供商的 userinfo 端点读取 `sub`、`email`、`email_verified`、`name` 和 `preferred_username`。
- **账号按已验证的邮箱匹配。** 首次登录时，提供商账号会关联到邮箱相同的 Baton 账号；允许注册时则新建账号。因此，谁能在提供商里把某个邮箱标为已验证，谁就能登录这个邮箱对应的 Baton 账号。
- **提供商没有标为已验证的邮箱，Baton 拒绝登录**（`email_verified` 缺失或为 `false`）。
- 之后在提供商里修改某人的邮箱，不会修改 Baton 里的邮箱。Baton 通过提供商的 subject 继续把他登录到同一个账号。
- 登录之后，Baton 不再回头向提供商核实。即使此人在提供商里已被停用，Baton 会话仍在 `BATON_AUTH_TOKEN_TTL`（默认 30 天）内有效，所以离职交接也要在 Baton 里处理（见文末清单）。

## Keycloak 客户端

示例使用名为 `corp` 的 realm；还没有的话先建一个（左上角的 realm 下拉 → **Create realm**）。在 realm 中新建客户端（**Clients → Create client**）：

| 设置 | 取值 |
| --- | --- |
| Client type | OpenID Connect |
| Client ID | `baton`（任意值，填入 `BATON_OIDC_CLIENT_ID`） |
| Client authentication | 开启 |
| Authorization | 关闭 |
| Authentication flow | 只勾选 **Standard flow**。关闭 Direct access grants、Implicit flow、Service accounts、设备授权和 CIBA。 |
| Require PKCE | 可选。开启后 **PKCE Method** 选 `S256`（Keycloak 26.8 在 **Capability config** 里，较早的版本在 **Advanced** 标签页）。Baton 每次都发送 challenge，开不开都能登录。 |
| Valid redirect URIs | `https://baton.example.com/api/auth/oauth/oidc/callback` |
| Valid post logout redirect URIs | `https://baton.example.com/login` |
| Web origins | 留空，Baton 的页面不会在浏览器里直接调用 Keycloak。 |

在客户端的 **Credentials** 标签页复制密钥，填入 `BATON_OIDC_CLIENT_SECRET`。

两个 URI 都要精确匹配：协议、主机、端口和路径与 `BATON_APP_URL` 一致，末尾不加斜杠。退出后的跳转 URI 让 Baton 的「退出登录」同时结束 Keycloak 会话；缺少它时，退出后 Keycloak 停在「Invalid redirect uri」错误页，没有回到 Baton 的链接；Baton 的会话此时已经结束。

### Keycloak 对外公布的主机名

Baton 读取 `https://sso.example.com/realms/corp/.well-known/openid-configuration`，使用其中列出的端点。浏览器打开授权端点和退出端点；Baton **服务端**调用发现、令牌和 userinfo 端点。这些端点都使用 Keycloak 对外公布的主机名（`KC_HOSTNAME`），因此这个主机名必须同时能被成员的浏览器**和** Baton 服务端容器解析并访问。公布 `localhost` 或只在内网可用的名字，会让其中一方失败。在服务端上检查：

```sh
docker compose -f deploy/docker-compose.prod.yml exec server curl -fsS https://sso.example.com/realms/corp/.well-known/openid-configuration
```

### 已验证的邮箱

把用户的邮箱标为已验证（**Users → 用户 → Email verified**），或开启 realm 的 **Verify email**，让用户自己确认。Keycloak 26 的用户资料默认要求填写姓和名，缺少的用户登录时会先被要求补全。不要在一个把邮箱视为已验证的 realm 里允许用户自行修改邮箱。

其他提供商：Okta 和 Google 默认发送 `email_verified`。Microsoft Entra ID 的 userinfo 端点默认不发送它，需要在租户里配置，使这个声明出现，且只对目录能控制的地址为 `true`，正式启用前用测试账号核对。没有它时，所有 Entra 登录都会以 `email_not_verified` 失败。

## Baton 配置

在 `deploy/.env.prod` 中：

```sh
BATON_APP_URL=https://baton.example.com
BATON_OIDC_ISSUER_URL=https://sso.example.com/realms/corp
BATON_OIDC_CLIENT_ID=baton
BATON_OIDC_CLIENT_SECRET=<客户端密钥>
BATON_OIDC_DISPLAY_NAME=公司 SSO

# 首次登录时谁可以创建账号
BATON_ALLOW_SIGNUP=false
BATON_ALLOWED_EMAIL_DOMAINS=example.com

# 可选：只允许单点登录
BATON_EMAIL_CODE_LOGIN=false
```

- `BATON_OIDC_ISSUER_URL` 填 realm 地址，不带 `/.well-known/...`。
- `BATON_OIDC_DISPLAY_NAME` 是按钮上的名字（「使用 公司 SSO 单点登录」）。
- `BATON_ALLOW_SIGNUP`、`BATON_ALLOWED_EMAILS` 和 `BATON_ALLOWED_EMAIL_DOMAINS` 对单点登录和邮箱验证码同样生效。有待处理邀请的人总能创建账号。
- `BATON_EMAIL_CODE_LOGIN=false` 关闭邮箱验证码登录：登录页只显示身份提供商按钮，服务端拒绝发送和校验登录验证码。关闭时如果没有完整配置 OIDC 或 GitHub，服务端拒绝启动。命令行仍通过浏览器登录（`baton login`）；注销账号仍需要发到账号邮箱的验证码确认，所以邮件发送仍要配置好。
- **桌面端暂不支持单点登录。** 它只提供邮箱验证码登录；`BATON_EMAIL_CODE_LOGIN=false` 时，桌面端登录页会提示改用浏览器打开 Baton。

修改这些值后重启服务端。

## 验证配置

1. `curl https://baton.example.com/api/auth/providers` 列出 `{"id":"oidc","name":"公司 SSO"}`，`email_code` 与你的设置一致。
2. 在浏览器无痕窗口中用测试用户登录。完成后回到 Baton，**设置 → 个人资料 → 登录设备与会话管理** 中能看到这个会话。
3. 退出登录。浏览器经过 Keycloak 回到 Baton 登录页；再次登录时 Keycloak 会要求输入密码。
4. 用一个邮箱未验证的用户登录：登录页给出说明，服务端日志有一行 `sign-in failed`，带 `reason=email_not_verified`。
5. 在工作站上运行 `baton login`：浏览器打开后经 Keycloak 登录，命令行显示登录的账号。

## 登录页的错误码

登录失败会回到 `/login?error=<错误码>`。服务端日志记录 `sign-in failed`，带 `provider`、`reason`，有上游状态时带 `upstream_status`。日志从不记录授权码、令牌、客户端密钥和 state。

| 错误码 | 含义 | 排查方向 |
| --- | --- | --- |
| `cancelled` | 用户在提供商处取消或拒绝了授权。 | 无需处理，重新登录即可。 |
| `state_invalid` | 登录超过 10 分钟、在另一个浏览器里完成，或 state cookie 丢失。 | 浏览器是否阻止了 Baton 站点的 cookie；`BATON_APP_URL` 是否与成员实际访问的地址一致。 |
| `email_not_verified` | 提供商没有声明邮箱已验证。 | 提供商中该用户的邮箱验证状态；Entra ID 的声明配置。 |
| `signup_not_allowed` | 没有这个邮箱的 Baton 账号，且不允许它注册。 | 邀请此人，或调整 `BATON_ALLOWED_EMAIL_DOMAINS`。 |
| `provider_error` | 提供商拒绝了 Baton 的请求，或返回了 Baton 无法使用的内容。 | 客户端密钥、是否开启 Standard flow；日志中的 `upstream_status`（例如密钥错误时为 401）。 |
| `provider_unavailable` | Baton 连不上提供商、请求超时，或提供商返回 5xx 或 429。 | 服务端能否访问 Keycloak 公布的主机名；Keycloak 是否正常运行。 |
| `not_configured` | 服务端没有配置这个提供商。 | `BATON_OIDC_*` 变量。 |
| `server_error` | Baton 内部出错。 | 同一时间的服务端日志。 |

重定向 URI 不匹配或客户端被停用时，浏览器停在 Keycloak 自己的错误页（「Invalid parameter: redirect_uri」「Client disabled」），不会回到 Baton，也就没有错误码：这时检查客户端的重定向 URI 和启用状态。

登录失败后重试时，Keycloak 的会话还在，所以会直接用同一个 Keycloak 用户再登录一次。登错了账号的人要先在 Keycloak 退出。

## 离职清单

1. **在 Keycloak 中停用此人**（用户详情页的 **Enabled** 开关），并结束其 Keycloak 会话（**Users → 用户 → Sessions → Logout all sessions**），阻止新的登录。先做这一步：Baton 里的移除和「退出所有设备」不会结束 Keycloak 会话，此人在 Keycloak 里仍启用时可以不输密码直接重新登录 Baton。
2. **把此人从所有 Baton 工作区移除**（**设置 → 成员与邀请 → 移除**）。最后一个成员身份结束时，Baton 在同一步撤销该账号的全部会话和个人访问令牌，删除未使用的执行端配置令牌，并断开其网页和执行端连接。其命令行和执行端随即停止工作。
3. 如果此人还需要暂时保留成员身份（例如交接期间），改用同一页面上的 **退出所有设备**。它撤销同样的凭据，但不移除成员。只有在此人所属的每个工作区都是所有者或管理员、且角色都不低于此人的操作者才能使用。
4. 检查 **运行时**：此人的机器已离线。
5. **把这个邮箱地址交给别人之前**，先处理旧的 Baton 账号：账号按已验证邮箱匹配，新的持有人会登录到旧账号，沿用其名称和作者记录。请离职人员在离开前注销账号（**设置 → 个人资料 → 注销账号**），否则不要复用这个地址。
