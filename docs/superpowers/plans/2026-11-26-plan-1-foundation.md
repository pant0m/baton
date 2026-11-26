# 计划一：基座（仓库骨架、登录、工作区、令牌、命令行、网页外壳） Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 搭好 Baton 的仓库骨架，做到一条命令起本地环境、用邮箱验证码登录即注册、创建工作区后看到空的应用外壳，并能用 API 令牌和命令行访问。

**Architecture:** Go 服务（Chi + pgx + sqlc）连 PostgreSQL，请求按 `router → middleware → handler → service → sqlc` 分层；`baton` 命令行和服务端共用一个 Go 模块。前端是 pnpm 工作区：`core`（接口和状态）、`ui`（基础组件）、`views`（业务页面）三个共享包，加一个 Next.js 应用。工作区由网址里的 `slug` 决定。

**Tech Stack:** Go 1.27、chi v5、pgx v5、sqlc、golang-jwt v5、cobra；PostgreSQL 17（Docker Compose）；Node ≥ 22、pnpm 10.28.2、Turborepo、Next.js 16、React 19、TanStack Query 5、Zustand 5、zod 4、Tailwind 4、Vitest 4、Playwright。

**Spec:** `docs/superpowers/specs/2026-11-26-agent-collab-platform-design.md`，以及仓库根目录的 `AGENTS.md`。

## 全部计划的顺序

设计覆盖多个子系统，拆成四份计划，每份做完都是能运行、能测试的软件。后三份在前一份完成后再写，因为它们依赖前一份定下的接口。

| 计划 | 内容 | 做完能做什么 |
|---|---|---|
| **一（本文件）** | 仓库骨架、迁移、邮箱验证码登录、工作区、API 令牌、命令行、网页外壳 | 登录、创建工作区、看到空外壳、命令行登录 |
| 二 | 项目、状态库、工作流、任务、子任务、评论讨论串、附件、置顶、看板、实时推送 | 人自己用看板管任务 |
| 三 | 智能体、技能（含三种导入）、MCP、运行队列、执行端、Pi 适配器、运行令牌、执行日志、AI 生成智能体、归档 | 把任务指派给智能体并看它执行 |
| 四 | @ 路由、工作流交接触发、小队和两种协作模式、聊天、对运行中的智能体插话 | 多智能体协作 |

## Global Constraints

- 不得复制参考项目的源代码、SQL、测试、提示词、界面文案和素材（`AGENTS.md`"参考项目和红线"）。
- 不建外键，不用级联删除和级联更新。
- 所有业务表带 `workspace_id`，所有业务查询按它过滤。
- `server/pkg/db/generated` 由 sqlc 生成，不手改。迁移文件只增不改，编号是当前最大值加一。
- 标识符、代码注释、提交信息用英文。面向用户的文案用中文，集中放在 `packages/views/i18n/zh.ts`，组件里不写中文字面量。
- `packages/core` 不引入界面库、`react-dom`、`next/*`，不读 `process.env`，不直接读写 Cookie 和 Web Storage。`packages/ui` 不引用 `core`。`packages/views` 不定义状态仓库，不引入 `next/*`。
- 接口返回的 JSON 在 `packages/core` 用 zod 解析，不用 `as T`。
- 默认测试不得查找或执行机器上真实安装的智能体 CLI。
- 提交用约定式提交，一次提交只做一件事。用户已同意各任务末尾的本地提交；不推送。
- Go 模块路径 `baton/server`。环境变量前缀 `BATON_`。本地端口：数据库 5433，服务 8080，网页 3000。
- 验证码明文、令牌明文不写进数据库，不写进日志（开发模式下打印验证码除外，见 Task 5）。
- 本机 shell 每条命令会打印一行 `ERROR: GVM_ROOT not set`，与本项目无关，忽略。若 `go version` 没有输出，先执行 `export PATH="$HOME/.gvm/gos/go1.27.3/bin:$PATH"`。

## Review Focus

1. 验证码填错、过期、已用过、错太多次：四种情况返回同样的状态码和同样的响应体；错满 5 次后正确的码也不再有效。→ Task 5
2. 用 Cookie 登录的写请求没带 CSRF 头：返回 403，数据不变；用 Bearer 令牌的请求不受影响。→ Task 5、Task 7
3. 命令行授权页收到的回调端口参数被改成别的主机或非法端口：页面拒绝授权，不创建令牌，不跳转。→ Task 10
4. 两个请求同时用同一个网址名创建工作区：一个成功，另一个返回 409，不是 500。→ Task 6
5. 请求时数据库不可用：`/health` 返回 503，其他接口返回 500 且是统一的错误格式，服务进程不退出。→ Task 4、Task 5

---

### Task 1: 仓库骨架和本地数据库

**Files:**
- Create: `.gitignore`、`.env.example`、`docker-compose.yml`、`Makefile`
- Create: `server/go.mod`、`server/cmd/server/main.go`（只有空的 `main`）

**Interfaces:**
- Produces: `make db-up`、`make db-down`、`make db-reset`；环境变量 `BATON_DB_PORT`（默认 `5433`）、`BATON_DATABASE_URL`（默认 `postgres://baton:baton@localhost:5433/baton?sslmode=disable`）、`BATON_TEST_DATABASE_URL`（默认同上但库名为 `postgres`）。

- [ ] **Step 1:** 写 `docker-compose.yml`：一个服务 `postgres`，镜像 `postgres:17`，用户、密码、库名都是 `baton`，端口 `${BATON_DB_PORT:-5433}:5432`，命名卷 `baton_pgdata`，`pg_isready` 健康检查。
- [ ] **Step 2:** 写 `Makefile`，变量 `GO ?= go`，目标 `db-up`（`docker compose up -d --wait postgres`）、`db-down`（`docker compose stop postgres`）、`db-reset`（删卷后重起）。`Makefile` 开头读取 `.env`（存在时）。
- [ ] **Step 3:** 写 `.env.example`（上面三个变量，加 `BATON_ENV=development`、`BATON_HOST=127.0.0.1`、`BATON_PORT=8080`、`BATON_JWT_SECRET=`、`BATON_APP_URL=http://localhost:3000`、`BATON_DEV_VERIFICATION_CODE=888888`、`BATON_ALLOW_SIGNUP=true`、`BATON_ALLOWED_EMAILS=`、`BATON_ALLOWED_EMAIL_DOMAINS=`、`BATON_AUTH_TOKEN_TTL=720h`）和 `.gitignore`（`.env`、`node_modules/`、`.next/`、`.turbo/`、`server/bin/`、`.baton-dev/`、`*.log`）。
- [ ] **Step 4:** `cd server && go mod init baton/server`，Go 版本写 `1.27`。
- [ ] **Step 5: 验证**

Run: `make db-up && docker compose ps --format '{{.Service}} {{.Health}}' && (cd server && go build ./...)`
Expected: 输出含 `postgres healthy`，构建无错误。

- [ ] **Step 6: Commit** `chore: scaffold repository and local database`

### Task 2: 迁移运行器和测试数据库

**Files:**
- Create: `server/internal/migrations/migrations.go`、`migrations_test.go`
- Create: `server/internal/testutil/db.go`
- Create: `server/cmd/migrate/main.go`
- Create: `server/migrations/embed.go`（`//go:embed *.sql` 导出 `FS`）、`001_extensions.up.sql`、`001_extensions.down.sql`
- Modify: `Makefile`（加 `migrate-up`、`migrate-down`）

**Interfaces:**
- Produces:
  - `migrations.Up(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) (applied []string, err error)`
  - `migrations.Down(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS, steps int) (reverted []string, err error)`
  - `testutil.NewDB(t *testing.T) *pgxpool.Pool`：用 `BATON_TEST_DATABASE_URL` 连上后新建一个随机名字的库，对它执行全部迁移，`t.Cleanup` 里删库。连不上时 `t.Fatalf`，消息里写明先运行 `make db-up`。
  - `testutil.NewEmptyDB(t *testing.T) *pgxpool.Pool`：同上但不执行迁移。
- 文件命名 `NNN_name.up.sql` / `NNN_name.down.sql`，`NNN` 是三位数字。记录表 `schema_migrations(version text primary key, applied_at timestamptz not null default now())`，`version` 存 `NNN_name`。
- 每个文件在自己的事务里执行并写入记录。

- [ ] **Step 1: 写失败的测试**（用 `testing/fstest.MapFS` 和 `testutil.NewEmptyDB`）

```go
func TestUpAppliesInNumericOrderAndSkipsApplied(t *testing.T)
// fs: 002_b.up.sql (create table b), 001_a.up.sql (create table a)
// first Up returns ["001_a","002_b"]; second Up returns []; both tables exist.

func TestUpRollsBackFailingFile(t *testing.T)
// fs: 001_a.up.sql ok; 002_bad.up.sql = "create table c(id int); select nope();"
// Up returns error naming "002_bad"; schema_migrations has only 001_a; table c does not exist.

func TestUpRejectsDuplicateNumber(t *testing.T)
// fs: 001_a.up.sql, 001_b.up.sql -> error mentions "001"; nothing applied.

func TestDownRevertsLatestFirst(t *testing.T)
// after Up of 001_a, 002_b: Down(steps=1) returns ["002_b"]; table b gone, table a remains.
```

- [ ] **Step 2:** Run: `cd server && go test ./internal/migrations/` — Expected: 编译失败，`migrations.Up` 未定义。
- [ ] **Step 3:** 实现 `testutil.NewEmptyDB`、`testutil.NewDB`、`migrations.Up`、`migrations.Down`。
- [ ] **Step 4:** Run: `cd server && go test ./internal/migrations/` — Expected: PASS。
- [ ] **Step 5:** 写 `001_extensions`（`CREATE EXTENSION IF NOT EXISTS pgcrypto;`）。写 `cmd/migrate`：参数 `up` 或 `down [steps]`，读 `BATON_DATABASE_URL`，逐行打印执行了哪些文件。`Makefile` 加两个目标。
- [ ] **Step 6: 验证** Run: `make migrate-up && make migrate-up` — Expected: 第一次打印 `001_extensions`，第二次打印没有待执行的迁移。
- [ ] **Step 7: Commit** `feat(server): add migration runner and test database helper`

### Task 3: 账号、验证码、工作区、令牌的表与查询

**Files:**
- Create: `server/migrations/002_users`、`003_verification_codes`、`004_workspaces`、`005_members`、`006_access_tokens`（各有 `.up.sql` 和 `.down.sql`）
- Create: `server/sqlc.yaml`、`server/pkg/db/queries/users.sql`、`verification_codes.sql`、`workspaces.sql`、`members.sql`、`access_tokens.sql`
- Create: `server/pkg/db/generated/`（生成）、`server/pkg/db/queries_test.go`
- Modify: `Makefile`（加 `sqlc`：`$(GO) run github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION) generate`，`SQLC_VERSION` 写死为实现时的最新稳定版）

**Interfaces:**
- 表（主键都是 `id uuid primary key default gen_random_uuid()`，都有 `created_at timestamptz not null default now()`，无外键）：
  - `users`：`email text not null`（存小写，唯一）、`name text not null`
  - `verification_codes`：`email text not null`（存小写）、`code_hash text not null`、`expires_at timestamptz not null`、`attempts int not null default 0`、`consumed_at timestamptz`、`invalidated_at timestamptz`；索引 `(email, created_at desc)`
  - `workspaces`：`name text not null`、`slug text not null unique`、`issue_prefix text not null`
  - `members`：`workspace_id uuid not null`、`user_id uuid not null`、`role text not null`（`owner` / `admin` / `member`），唯一 `(workspace_id, user_id)`
  - `access_tokens`：`user_id uuid not null`、`name text not null`、`token_hash text not null unique`、`token_prefix text not null`、`expires_at timestamptz`（空表示永不过期）、`last_used_at timestamptz`、`revoked_at timestamptz`
- sqlc 配置：引擎 `postgresql`，`sql_package: pgx/v5`，包名 `db`，输出 `pkg/db/generated`，`emit_json_tags: true`，`emit_empty_slices: true`。
- Produces（生成的方法名）：`CreateUser`、`GetUserByEmail`、`GetUserByID`、`UpdateUserName`、`CreateVerificationCode`、`InvalidateVerificationCodes(email)`、`GetLatestUsableVerificationCode(email, now)`（未使用、未作废、未过期的最新一条，`FOR UPDATE`）、`IncrementVerificationAttempts(id)`、`ConsumeVerificationCode(id)`、`CreateWorkspace`、`GetWorkspaceByID`、`GetWorkspaceBySlug`、`ListWorkspacesForUser`（带各自的 `role`）、`CreateMember`、`GetMember(workspace_id, user_id)`、`CreateAccessToken`、`GetUsableAccessTokenByHash(hash, now)`（排除已撤销和已过期）、`ListAccessTokensForUser`（排除已撤销）、`RevokeAccessToken(id, user_id)`、`TouchAccessToken(id)`、`ExtendAccessToken(id, expires_at)`。

- [ ] **Step 1: 写失败的测试**（用 `testutil.NewDB`）

```go
func TestUserEmailIsUnique(t *testing.T)                 // second CreateUser with the same email -> unique violation
func TestWorkspaceSlugIsUnique(t *testing.T)             // second CreateWorkspace with the same slug -> unique violation
func TestUsableAccessTokenExcludesRevokedAndExpired(t *testing.T)
// active -> found; expires_at in the past -> pgx.ErrNoRows; revoked -> pgx.ErrNoRows; expires_at NULL -> found.
func TestRevokeAccessTokenRequiresOwner(t *testing.T)    // RevokeAccessToken(id, otherUserID) affects 0 rows
func TestLatestUsableVerificationCode(t *testing.T)
// returns the newest; skips consumed, invalidated and expired rows; other emails are not returned.
```

- [ ] **Step 2:** Run: `cd server && go test ./pkg/db/` — Expected: 编译失败，包 `generated` 不存在。
- [ ] **Step 3:** 写五个迁移、`sqlc.yaml`、五个查询文件，运行 `make sqlc`。
- [ ] **Step 4:** Run: `cd server && go test ./pkg/db/ ./internal/migrations/` — Expected: PASS。
- [ ] **Step 5: Commit** `feat(server): add account, workspace and token tables`

### Task 4: 服务入口、配置、统一错误格式、健康检查

**Files:**
- Create: `server/internal/config/config.go`、`config_test.go`
- Create: `server/internal/handler/handler.go`、`respond.go`、`health.go`、`health_test.go`
- Create: `server/internal/testutil/http.go`
- Modify: `server/cmd/server/main.go`、`Makefile`（加 `server`、`test`）

**Interfaces:**
- Produces:
  - `config.Load() (Config, error)`，字段和规则：

    | 字段 | 变量 | 默认 | 规则 |
    |---|---|---|---|
    | `DatabaseURL string` | `BATON_DATABASE_URL` | 无 | 必填 |
    | `Env string` | `BATON_ENV` | `development` | 只能是 `development` 或 `production` |
    | `Host string` | `BATON_HOST` | `127.0.0.1` | |
    | `Port int` | `BATON_PORT` | `8080` | |
    | `JWTSecret []byte` | `BATON_JWT_SECRET` | 无 | 必填，至少 32 字节 |
    | `AppURL string` | `BATON_APP_URL` | `http://localhost:3000` | |
    | `DevVerificationCode string` | `BATON_DEV_VERIFICATION_CODE` | `888888` | 必须是 6 位数字；`Env` 为 `production` 时强制为空 |
    | `AllowSignup bool` | `BATON_ALLOW_SIGNUP` | `true` | |
    | `AllowedEmails []string` | `BATON_ALLOWED_EMAILS` | 空 | 逗号分隔，转小写 |
    | `AllowedEmailDomains []string` | `BATON_ALLOWED_EMAIL_DOMAINS` | 空 | 逗号分隔，转小写 |
    | `AuthTokenTTL time.Duration` | `BATON_AUTH_TOKEN_TTL` | `720h` | Go 时长或正整数秒；小于 60 秒按 60 秒 |

  - `DevVerificationCode` 非空而 `Host` 不是回环地址（`127.0.0.1`、`::1`、`localhost`）时，`Load` 报错。消息写明：固定验证码下任何人都能登录，要对外监听请设 `BATON_ENV=production`。
  - `handler.New(deps handler.Deps) *handler.Handler`；`Deps{Pool *pgxpool.Pool; Queries *db.Queries; Config config.Config; Now func() time.Time; Logger *slog.Logger}`；`(*Handler).Routes() http.Handler`。
  - `writeJSON(w http.ResponseWriter, status int, v any)`；`writeError(w http.ResponseWriter, status int, code string, message string)`，响应体 `{"error":{"code":"...","message":"..."}}`。
  - 恢复中间件：处理函数 panic 时记录日志并返回 `500` 和 `{"error":{"code":"internal","message":"internal error"}}`。
  - `GET /health`：数据库可达返回 `200 {"status":"ok"}`，否则 `503 {"status":"unavailable"}`。
  - `testutil.NewServer(t *testing.T, opts ...testutil.Option) *testutil.Server`；`Server{URL string; Pool *pgxpool.Pool; Clock *testutil.Clock; Logs *bytes.Buffer}`；选项 `WithConfig(func(*config.Config))`。默认配置：`development`、固定验证码 `888888`、32 字节的测试密钥。`Clock.Advance(d)` 推进 `Deps.Now`。
  - `make server`（`go run ./cmd/server`）、`make test`（`cd server && go test ./...`）。

- [ ] **Step 1: 写失败的测试**

```go
// config_test.go
func TestLoadRequiresDatabaseURLAndSecret(t *testing.T)        // each missing -> error containing the variable name
func TestLoadRejectsShortSecret(t *testing.T)                  // 31 bytes -> error
func TestLoadDefaults(t *testing.T)
// Env "development", Host "127.0.0.1", Port 8080, DevVerificationCode "888888", AllowSignup true, AuthTokenTTL 720h
func TestProductionClearsDevCode(t *testing.T)                 // BATON_ENV=production + code set -> DevVerificationCode == ""
func TestDevCodeMustBeSixDigits(t *testing.T)                  // "12345", "abcdef" -> error
func TestDevCodeRefusesNonLoopbackHost(t *testing.T)           // BATON_HOST=0.0.0.0 in development -> error mentioning BATON_ENV
func TestProductionAllowsNonLoopbackHost(t *testing.T)
func TestAuthTokenTTLParsing(t *testing.T)                     // "3600" -> 1h; "90m" -> 90m; "10s" -> 60s; "x" -> error
func TestAllowlistsAreLowercasedAndTrimmed(t *testing.T)       // " A@X.com , b@y.com" -> ["a@x.com","b@y.com"]

// health_test.go
func TestHealthOK(t *testing.T)                                // 200, body {"status":"ok"}
func TestHealthUnavailableWhenDatabaseIsDown(t *testing.T)     // pool.Close() -> 503 {"status":"unavailable"}
func TestPanicBecomesInternalError(t *testing.T)
// a test-only route that panics -> 500 {"error":{"code":"internal","message":"internal error"}}; a following request still gets 200.
```

- [ ] **Step 2:** Run: `cd server && go test ./internal/config/ ./internal/handler/` — Expected: 编译失败。
- [ ] **Step 3:** 实现上述接口。`main.go`：加载配置、建连接池、在 `Host:Port` 上启动 HTTP 服务，启动日志写明当前是开发模式（固定验证码）还是生产模式；收到 SIGINT/SIGTERM 时在 10 秒内优雅退出。
- [ ] **Step 4:** Run: `make test` — Expected: PASS。
- [ ] **Step 5: 验证** 在 `.env` 里填好 `BATON_JWT_SECRET` 后 Run: `make server &` 然后 `curl -s localhost:8080/health` — Expected: `{"status":"ok"}`。停掉服务。
- [ ] **Step 6: Commit** `feat(server): add server entrypoint, config and health check`

### Task 5: 邮箱验证码登录、注册限制、会话、CSRF

**Files:**
- Create: `server/internal/auth/code.go`、`session.go`、`auth_test.go`
- Create: `server/internal/service/account.go`、`signup.go`、`account_test.go`、`signup_test.go`
- Create: `server/internal/middleware/auth.go`、`csrf.go`、`middleware_test.go`
- Create: `server/internal/handler/auth.go`、`me.go`、`auth_test.go`
- Modify: `server/internal/handler/handler.go`（挂路由）

**Interfaces:**
- Consumes: Task 3 的查询，Task 4 的 `writeJSON` / `writeError` / `testutil.NewServer` / `Config`。
- Produces:
  - `auth.NewCode() (plain string, err error)`：6 位数字，`crypto/rand`，保留前导零。`auth.HashCode(plain string) string`：SHA-256 十六进制。
  - `auth.SignSession(secret []byte, userID uuid.UUID, now time.Time, ttl time.Duration) (string, error)`（HS256）；`auth.ParseSession(secret []byte, token string, now time.Time) (userID uuid.UUID, expiresAt time.Time, err error)`
  - `service.SignupAllowed(cfg config.Config, email string) bool`，按顺序判断：邮箱在 `AllowedEmails` 里 → 允许；域名在 `AllowedEmailDomains` 里 → 允许；两个名单都为空且 `AllowSignup` 为真 → 允许；否则拒绝。
  - `service.AccountService`：
    - `SendCode(ctx, email string) (devCode string, err error)`：邮箱去空白转小写，必须含 `@`。邮箱不是已有用户且 `SignupAllowed` 为假 → `ErrSignupNotAllowed`。先作废这个邮箱之前的码，再建新码，有效期 10 分钟。配置了 `DevVerificationCode` 时新码就是它，并作为 `devCode` 返回；否则生成随机码，`devCode` 为空，并把码写进日志（一行，含邮箱），因为第一版不发邮件。
    - `VerifyCode(ctx, email, code string) (user db.User, isNew bool, err error)`：在一个事务里校验验证码；用户不存在时再判一次 `SignupAllowed`，通过则创建，`name` 取邮箱 `@` 前面的部分。
    - `UpdateName(ctx, userID uuid.UUID, name string) (db.User, error)`：去空白后 1 到 80 个字符。
  - 验证码校验规则：取这个邮箱最新一条可用的码并加锁；没有 → 失败；`attempts >= 5` → 失败；哈希不符 → `attempts` 加一后失败；相符 → 标记已使用。失败一律返回 `ErrInvalidCode`。
  - 错误值：`service.ErrInvalidCode`、`service.ErrSignupNotAllowed`、`service.ErrValidation{Field, Message}`
  - `middleware.RequireUser(deps)`：从 Cookie `baton_session` 取会话，成功后把用户和认证方式（`cookie`）放进上下文。会话剩余时间不足 `AuthTokenTTL` 的一半时，在这次响应里重新签发一个满期的会话 Cookie。`middleware.UserFrom(ctx) (db.User, bool)`；`middleware.AuthMethodFrom(ctx) string`。
  - `middleware.RequireCSRF`：认证方式是 `cookie` 且方法不是 `GET` / `HEAD` / `OPTIONS` 时，请求头 `X-CSRF-Token` 必须等于 Cookie `baton_csrf` 且非空，否则 `403 code=csrf`。用常数时间比较。
  - 接口：
    - `POST /api/auth/send-code` `{email}` → `200 {"sent":true,"expires_in":600}`，开发模式下另有 `"dev_code":"888888"`。邮箱格式不对 → `400 code=validation`；不允许注册 → `403 code=signup_not_allowed`
    - `POST /api/auth/verify-code` `{email,code}` → `200 {"user":{id,email,name},"is_new":true|false}`，并设置 `baton_session` 和 `baton_csrf` 两个 Cookie；失败 → `401 code=invalid_code`，消息固定为 `invalid or expired code`
    - `POST /api/auth/logout`（需登录）→ `204`，清除两个 Cookie
    - `GET /api/me`（需登录）→ `200 {"user":{id,email,name},"workspaces":[{id,name,slug,issue_prefix,role}]}`；未登录 → `401 code=unauthorized`
    - `PATCH /api/me` `{name}`（需登录）→ `200 {"user":{...}}`
  - Cookie：`baton_session` 是 `HttpOnly`；`baton_csrf` 是 32 字节随机数的十六进制，不是 `HttpOnly`。两者都是 `SameSite=Lax`、`Path=/`、有效期等于 `AuthTokenTTL`；`AppURL` 是 https 时加 `Secure`。
  - 需登录的路由统一套 `RequireUser` 再套 `RequireCSRF`。

- [ ] **Step 1: 写失败的测试**

```go
// auth_test.go (package auth)
func TestNewCodeShape(t *testing.T)                    // 200 codes: each matches ^[0-9]{6}$
func TestParseSessionReturnsExpiry(t *testing.T)       // signed at T with ttl 2h -> expiresAt == T+2h
func TestParseSessionRejectsExpired(t *testing.T)
func TestParseSessionRejectsWrongSecret(t *testing.T)
func TestParseSessionRejectsGarbage(t *testing.T)      // "", "abc", "a.b.c" -> error, no panic

// signup_test.go
func TestSignupAllowed(t *testing.T)
// table: no lists + AllowSignup true -> true; no lists + false -> false;
// email listed + AllowSignup false -> true; domain listed -> true;
// lists set, email not matching, AllowSignup true -> false.

// account_test.go
func TestVerifyCreatesUserOnFirstLogin(t *testing.T)   // isNew true, name "alice" for alice@x.com; second login isNew false, same id
func TestDevCodeIsUsedWhenConfigured(t *testing.T)     // SendCode returns "888888"; VerifyCode("888888") ok
func TestRandomCodeIsLoggedWhenNoDevCode(t *testing.T) // devCode ""; log buffer contains a 6-digit code and the email; that code verifies
func TestCodeIsSingleUse(t *testing.T)
func TestCodeExpires(t *testing.T)                     // advance clock 11 minutes -> ErrInvalidCode
func TestNewCodeInvalidatesPrevious(t *testing.T)      // no dev code: SendCode twice; first code fails; second works
func TestFiveWrongAttemptsLockTheCode(t *testing.T)    // 5 wrong codes, then the correct one -> ErrInvalidCode
func TestEmailIsCaseInsensitive(t *testing.T)          // SendCode(" A@x.com "), VerifyCode("a@X.COM", code) ok
func TestSendCodeRejectsNewEmailWhenSignupClosed(t *testing.T)   // ErrSignupNotAllowed; no code row created
func TestExistingUserCanLogInWhenSignupClosed(t *testing.T)
func TestCodePlaintextIsNotStored(t *testing.T)        // no verification_codes column value equals the plaintext
func TestUpdateNameValidation(t *testing.T)            // "  " and an 81-char name -> ErrValidation Field "name"

// middleware_test.go
func TestSessionIsReissuedPastHalfLife(t *testing.T)
// ttl 720h: request at +100h sets no cookie; request at +400h sets a new baton_session valid until +1120h.
func TestBrokenCookieIs401(t *testing.T)               // "garbage", expired, signed with another secret -> 401 each, never 500
func TestCSRFRequiredForCookieWrites(t *testing.T)
// PATCH /api/me with cookie and no header -> 403 csrf and name unchanged; wrong header -> 403; matching header -> 200.
func TestCSRFNotRequiredForReads(t *testing.T)         // GET /api/me with cookie, no header -> 200

// handler/auth_test.go
func TestSendCodeReturnsDevCodeInDevelopment(t *testing.T)       // dev_code "888888", expires_in 600
func TestSendCodeOmitsDevCodeInProduction(t *testing.T)          // body has no "dev_code" key
func TestVerifySetsBothCookies(t *testing.T)           // baton_session HttpOnly; baton_csrf not HttpOnly, 64 hex chars
func TestVerifyFailuresAreIdentical(t *testing.T)      // wrong, expired, consumed, locked: each 401 with byte-identical body
func TestSignupNotAllowedIs403(t *testing.T)
func TestLogoutClearsCookies(t *testing.T)             // after logout, GET /api/me -> 401
func TestMeListsNoWorkspacesForNewUser(t *testing.T)   // "workspaces": []
func TestVerifyWhenDatabaseIsDownIs500WithErrorShape(t *testing.T)
// pool.Close(), POST /api/auth/verify-code -> 500 {"error":{"code":"internal",...}}; the server still answers a following request.
```

- [ ] **Step 2:** Run: `cd server && go test ./internal/auth/ ./internal/service/ ./internal/middleware/ ./internal/handler/` — Expected: 编译失败。
- [ ] **Step 3:** 实现 `auth` 包和 `signup.go`。
- [ ] **Step 4:** 实现 `AccountService`、两个中间件、五个接口并挂到路由上。
- [ ] **Step 5:** Run: `make test` — Expected: PASS。
- [ ] **Step 6: Commit** `feat(server): add email code login, sessions and csrf protection`

### Task 6: 工作区

**Files:**
- Create: `server/internal/service/workspace.go`、`slug.go`、`reserved_slugs.go`、`workspace_test.go`、`slug_test.go`
- Create: `server/internal/middleware/workspace.go`、`workspace_test.go`
- Create: `server/internal/handler/workspace.go`、`workspace_test.go`
- Modify: `server/internal/handler/handler.go`

**Interfaces:**
- Produces:
  - `service.ValidSlug(s string) bool`：2 到 40 个字符，只含小写字母、数字、连字符，首尾不是连字符，不含连续两个连字符，不在保留字里。
  - `service.ReservedSlugs`：`login`、`logout`、`onboarding`、`cli-auth`、`auth`、`api`、`settings`、`new`、`health`、`static`、`assets`、`admin`、`workspaces`、`invite`。
  - `service.ValidIssuePrefix(p string) bool`：匹配 `^[A-Z][A-Z0-9]{1,9}$`。
  - `service.DeriveIssuePrefix(slug string) string`：取 `slug` 里的字母和数字转大写，从第一个字母起取前 3 个字符；不足 2 个字符时返回 `BAT`。例：`acme-inc` → `ACM`，`go` → `GO`，`42-labs` → `LAB`，`123` → `BAT`。
  - `service.WorkspaceService.Create(ctx, userID uuid.UUID, in CreateWorkspaceInput{Name, Slug, IssuePrefix}) (db.Workspace, error)`：`Name` 去空白后 1 到 80 个字符；`Slug` 必须通过 `ValidSlug`；`IssuePrefix` 为空时用 `DeriveIssuePrefix(Slug)`，否则必须通过 `ValidIssuePrefix`。一个事务里建工作区和 `owner` 成员。`slug` 的唯一约束冲突转成 `ErrSlugTaken`。
  - 错误值：`service.ErrSlugTaken`，校验错误沿用 `service.ErrValidation`。
  - `middleware.RequireWorkspace(deps)`（用在 `RequireUser` 之后）：读请求头 `X-Workspace-ID`。缺失或不是 UUID → `400 code=workspace_required`；当前用户不是该工作区成员（含工作区不存在）→ `403 code=forbidden`。成功后把工作区和成员放进上下文。`middleware.WorkspaceFrom(ctx) (db.Workspace, db.Member, bool)`。
  - 接口：
    - `POST /api/workspaces` `{name,slug,issue_prefix?}`（需登录）→ `201 {id,name,slug,issue_prefix,role:"owner"}`；校验失败 → `400 code=validation`（带 `field`）；网址名已被占用 → `409 code=slug_taken`
    - `GET /api/workspace`（需登录和工作区）→ `200 {id,name,slug,issue_prefix,role}`
  - 之后所有工作区范围的接口都挂在同一个路由分组下，分组统一套 `RequireUser`、`RequireCSRF`、`RequireWorkspace`。

- [ ] **Step 1: 写失败的测试**

```go
// slug_test.go
func TestValidSlug(t *testing.T)
// ok: "ab", "acme-inc", "a1"; bad: "a", "-ab", "ab-", "a--b", "Acme", "ac me", "团队", 41 chars, "login", "api"
func TestValidIssuePrefix(t *testing.T)    // ok: "AB","ACM","A123456789"; bad: "", "A", "1AB", "abc", "ABCDEFGHIJK", "A-B"
func TestDeriveIssuePrefix(t *testing.T)   // "acme-inc"->"ACM", "go"->"GO", "42-labs"->"LAB", "123"->"BAT", "a"->"BAT"

// workspace_test.go (service)
func TestCreateWorkspaceMakesCreatorOwner(t *testing.T)   // slug "acme-inc" with empty prefix -> issue_prefix "ACM"; member role "owner"
func TestCreateWorkspaceKeepsGivenPrefix(t *testing.T)    // "XY" kept; "x!" -> ErrValidation Field "issue_prefix"
func TestCreateWorkspaceRejectsTakenSlug(t *testing.T)    // ErrSlugTaken; no second row
func TestConcurrentCreateWithSameSlug(t *testing.T)
// 8 goroutines, same slug, different users: exactly 1 nil error, 7 ErrSlugTaken; one workspace row, one member row.
func TestUserCanOwnSeveralWorkspaces(t *testing.T)

// workspace_test.go (middleware and handler)
func TestWorkspaceHeaderRequired(t *testing.T)            // no header -> 400 workspace_required; header "abc" -> 400
func TestNonMemberIsForbidden(t *testing.T)               // another user's workspace -> 403
func TestUnknownWorkspaceIsForbiddenNotNotFound(t *testing.T)   // random UUID -> 403, same body as non-member
func TestCreateWorkspaceEndpoint(t *testing.T)            // 201; then GET /api/me lists it with role "owner"
func TestCreateWorkspaceWithoutCSRFIs403(t *testing.T)
func TestTakenSlugIs409(t *testing.T)
func TestReservedSlugIs400(t *testing.T)                  // slug "login" -> 400 validation, field "slug"
```

- [ ] **Step 2:** Run: `cd server && go test ./internal/service/ ./internal/middleware/ ./internal/handler/` — Expected: FAIL。
- [ ] **Step 3:** 实现。
- [ ] **Step 4:** Run: `make test` — Expected: PASS。
- [ ] **Step 5: Commit** `feat(server): add workspaces and workspace scoping`

### Task 7: API 令牌

**Files:**
- Create: `server/internal/auth/token.go`、`token_test.go`
- Create: `server/internal/handler/tokens.go`、`tokens_test.go`
- Modify: `server/internal/middleware/auth.go`、`server/internal/handler/handler.go`

**Interfaces:**
- Produces:
  - `auth.NewAccessToken() (plain string, hash string, prefix string, err error)`：`plain` 是 `bat_` 加 40 个十六进制字符；`hash` 是 SHA-256 十六进制；`prefix` 是 `plain` 的前 12 个字符。`auth.HashAccessToken(plain string) string`。
  - `RequireUser` 另外接受 `Authorization: Bearer bat_...`：按哈希查可用的令牌，成功后认证方式为 `token`，并异步更新 `last_used_at`。同时带 Cookie 和 Bearer 时以 Bearer 为准。认证方式为 `token` 时把令牌记录也放进上下文。
  - 接口（都需登录）：
    - `POST /api/tokens` `{name, expires_in_days}` → `201 {id,name,token:"bat_...",prefix,expires_at,created_at}`。`expires_in_days` 只能是 `30`、`90`、`365` 或 `null`（永不过期），缺省为 `90`；`name` 去空白后 1 到 80 个字符。不合规 → `400 code=validation`
    - `GET /api/tokens` → `200 {"tokens":[{id,name,prefix,expires_at,last_used_at,created_at}]}`，不含已撤销的，不含 `token`
    - `DELETE /api/tokens/{id}` → `204`；不是自己的或不存在 → `404 code=not_found`；`id` 不是 UUID → `400 code=validation`
    - `POST /api/tokens/renew`：只接受 `token` 方式的认证（Cookie 认证 → `400 code=validation`）。当前令牌有过期时间且剩余不足 7 天 → 延长到现在起 90 天；否则不变。返回 `200 {"expires_at": ...}`

- [ ] **Step 1: 写失败的测试**

```go
func TestNewAccessTokenShape(t *testing.T)
// plain matches ^bat_[0-9a-f]{40}$; HashAccessToken(plain) == hash; prefix == plain[:12]; two calls differ.
func TestBearerTokenAuthenticates(t *testing.T)        // create via cookie, GET /api/me with Bearer -> same user id
func TestBearerWritesNeedNoCSRF(t *testing.T)          // PATCH /api/me with Bearer and no CSRF header -> 200
func TestDefaultExpiryIs90Days(t *testing.T)           // expires_at == now + 90*24h
func TestExpiryOptions(t *testing.T)                   // 30, 365, null ok; 7 and 0 -> 400
func TestExpiredTokenIs401(t *testing.T)               // advance clock 31 days on a 30-day token -> 401
func TestRevokedTokenIs401(t *testing.T)
func TestUnknownOrMalformedBearerIs401(t *testing.T)   // "Bearer bat_deadbeef", "Bearer ", "Basic x" -> 401
func TestListNeverReturnsPlaintext(t *testing.T)
func TestDeleteWithNonUUIDIs400(t *testing.T)
func TestDeleteSomeoneElsesTokenIs404(t *testing.T)    // and the token still works
func TestRenewExtendsOnlyNearExpiry(t *testing.T)
// 90-day token: renew at day 10 -> unchanged; renew at day 85 -> expires_at == now + 90 days.
func TestRenewLeavesNeverExpiringTokenAlone(t *testing.T)
func TestRenewWithCookieIs400(t *testing.T)
func TestPlaintextIsNotStored(t *testing.T)
```

- [ ] **Step 2:** Run: `cd server && go test ./internal/auth/ ./internal/handler/` — Expected: FAIL，`NewAccessToken` 未定义。
- [ ] **Step 3:** 实现。
- [ ] **Step 4:** Run: `make test` — Expected: PASS。
- [ ] **Step 5: Commit** `feat(server): add personal access tokens with expiry and renewal`

### Task 8: 命令行

**Files:**
- Create: `server/cmd/baton/main.go`
- Create: `server/internal/cli/root.go`、`config.go`、`client.go`、`login.go`、`browser.go`、`whoami.go`、`workspace.go`、`cli_test.go`、`login_test.go`
- Modify: `Makefile`（加 `cli`：构建到 `server/bin/baton`）

**Interfaces:**
- Consumes: Task 5、6、7 的接口；Task 10 的网页授权页（地址和参数在此约定）。
- Produces:
  - 配置文件 `$BATON_HOME/config.json`（`BATON_HOME` 默认 `~/.baton`），内容 `{"server_url","app_url","token","token_expires_at","workspace_id"}`，文件权限 `0600`。默认 `server_url` 为 `http://localhost:8080`，`app_url` 为 `http://localhost:3000`。
  - `cli.NewRootCmd(deps cli.Deps) *cobra.Command`；`Deps{Out, Err io.Writer; OpenBrowser func(url string) error; Now func() time.Time}`。
  - `cli.Client`：`NewClient(cfg Config) *Client`；`Do(ctx, method, path string, body, out any) error`。自动带 `Authorization` 和 `X-Workspace-ID`。服务端返回统一错误格式时返回 `*cli.APIError{Status, Code, Message}`。
  - 命令：
    - `baton version`
    - `baton config set <server_url|app_url|workspace_id> <value>`、`baton config get <key>`
    - `baton login`：在 `127.0.0.1` 的随机端口起一个临时监听，生成随机的 `state`，打开浏览器到 `{app_url}/cli-auth?port=<port>&state=<state>&name=<主机名>`，并把这个地址也打印出来。等待浏览器请求 `http://127.0.0.1:<port>/callback?token=...&state=...&expires_at=...`：`state` 相符就保存令牌和过期时间，回一个"可以关掉这个页面了"的简单页面；不符则回 400 且不保存。5 分钟没等到就超时退出。
    - `baton login --token`：不打开浏览器，从标准输入读令牌（终端下不回显）。也接受环境变量 `BATON_TOKEN`，这时不写入文件。
    - 两种登录成功后都请求 `/api/me`；用户只属于一个工作区时一并保存 `workspace_id`。
    - `baton whoami`：打印 `<name> <email>` 和当前工作区名。
    - `baton workspace list`、`baton workspace use <slug>`
  - 自动续期：每条需要登录的命令执行前，若保存的 `token_expires_at` 距现在不足 7 天，先调 `POST /api/tokens/renew` 并保存新的过期时间。续期失败不影响本条命令。

- [ ] **Step 1: 写失败的测试**（接口用 `httptest.Server` 模拟，`t.Setenv("BATON_HOME", t.TempDir())`）

```go
// login_test.go
func TestBrowserLoginSavesTokenFromCallback(t *testing.T)
// fake OpenBrowser parses port and state from the URL and GETs the callback with a token;
// config.json has the token, token_expires_at and the single workspace id; mode 0600.
func TestBrowserLoginRejectsWrongState(t *testing.T)       // callback with another state -> 400; nothing saved; command keeps waiting
func TestBrowserLoginListensOnLoopbackOnly(t *testing.T)   // the URL's port is bound on 127.0.0.1
func TestBrowserLoginPrintsURL(t *testing.T)               // output contains "/cli-auth?port="
func TestTokenLoginReadsStdin(t *testing.T)                // token piped on stdin is saved
func TestLoginWithBadTokenSavesNothing(t *testing.T)       // server 401 -> non-zero exit; no config.json

// cli_test.go
func TestWhoamiPrintsUserAndWorkspace(t *testing.T)
func TestWhoamiWithoutLoginExplainsHowToLogIn(t *testing.T)   // error contains "baton login"
func TestEnvTokenOverridesFileAndIsNotPersisted(t *testing.T)
func TestWorkspaceUseSavesIDBySlug(t *testing.T)              // unknown slug -> error listing available slugs
func TestAutoRenewWhenNearExpiry(t *testing.T)                // expires in 3 days -> renew called once, new expiry saved
func TestNoRenewWhenFarFromExpiry(t *testing.T)               // expires in 60 days -> renew not called
func TestRenewFailureDoesNotBlockCommand(t *testing.T)        // renew returns 500 -> whoami still prints
func TestClientMapsErrorBody(t *testing.T)                    // 403 {"error":{"code":"forbidden",...}} -> *APIError Code "forbidden"
func TestClientHandlesNonJSONError(t *testing.T)              // 502 with HTML body -> error mentioning status 502, no panic
```

- [ ] **Step 2:** Run: `cd server && go test ./internal/cli/` — Expected: 编译失败。
- [ ] **Step 3:** 实现。真实的 `OpenBrowser` 在 macOS 用 `open`，Linux 用 `xdg-open`，Windows 用 `rundll32 url.dll,FileProtocolHandler`；打不开时只提示用户手动打开打印出来的地址。
- [ ] **Step 4:** Run: `make test && make cli && ./server/bin/baton version` — Expected: PASS，并打印版本号。
- [ ] **Step 5: Commit** `feat(cli): add baton command with browser login`

### Task 9: 前端工作区和 `core` 包

**Files:**
- Create: `package.json`、`pnpm-workspace.yaml`、`turbo.json`、`tsconfig.base.json`、`eslint.config.mjs`
- Create: `packages/core/package.json`、`tsconfig.json`、`vitest.config.ts`
- Create: `packages/core/api/schema.ts`、`client.ts`、`errors.ts`、`index.ts`、`api.test.ts`
- Create: `packages/core/auth/queries.ts`、`mutations.ts`、`index.ts`
- Create: `packages/core/workspace/slug.ts`、`queries.ts`、`mutations.ts`、`index.ts`、`slug.test.ts`
- Create: `packages/core/platform/workspace.ts`、`storage.ts`、`last-workspace-store.ts`、`platform.test.ts`
- Create: `packages/core/paths/index.ts`、`cli-auth.ts`、`paths.test.ts`

**Interfaces:**
- 根 `package.json`：`"packageManager": "pnpm@10.28.2"`，`engines.node >=22`，脚本 `typecheck`、`lint`、`test`、`build`、`dev:web`（都经 `turbo`）。
- `pnpm-workspace.yaml`：`packages: [apps/*, packages/*]`，`catalog` 里写死 `react`、`react-dom`、`next`、`typescript`、`zod`、`zustand`、`@tanstack/react-query`、`tailwindcss`、`vitest`、`@testing-library/react`、`jsdom` 的版本。各包引用时写 `catalog:`。
- 包名 `@baton/core`，`exports` 直接指向 `.ts` 源文件。
- ESLint：`packages/core` 禁止引入 `react-dom`、`next/*`、`@baton/ui`、`@baton/views`，禁止 `process.env`、`document.cookie`、`localStorage`、`sessionStorage`（`platform/storage.ts` 除外）；`packages/ui` 禁止引入 `@baton/core`、`@baton/views`；`packages/views` 禁止引入 `next/*`。
- Produces:
  - `parseWithFallback<T>(schema: z.ZodType<T>, data: unknown, fallback: T, context: string): T`：解析失败时 `console.warn` 一次并返回 `fallback`。
  - `UserSchema`、`WorkspaceSchema`（`role` 遇到不认识的值时落到 `"member"`）、`MeSchema`、`SendCodeSchema`（`dev_code` 缺失时为 `null`）、`VerifyCodeSchema`、`AccessTokenSchema`、`CreatedAccessTokenSchema`
  - `class ApiError extends Error { status: number; code: string; field?: string }`
  - `createApiClient(opts: { baseUrl: string; fetch?: typeof fetch; getWorkspaceId?: () => string | null; getCsrfToken?: () => string | null }): ApiClient`
  - `ApiClient`：`sendCode(email)` → `{ devCode: string | null; expiresIn: number }`；`verifyCode(email, code)` → `{ user; isNew }`；`logout()`；`getMe()`；`updateName(name)`；`createWorkspace({ name, slug, issuePrefix? })`；`listTokens()`；`createToken({ name, expiresInDays })`；`revokeToken(id)`。
  - 请求带 `credentials: "include"`；有工作区 ID 时带 `X-Workspace-ID`；方法不是 `GET` 且 `getCsrfToken()` 有值时带 `X-CSRF-Token`。非 2xx 时抛 `ApiError`，响应体不是统一错误格式时 `code` 为 `"unknown"`；`fetch` 本身失败时 `status` 为 `0`、`code` 为 `"network"`。
  - `authKeys = { me: ["me"] }`；`meQueryOptions(api)`；`useSendCodeMutation(api)`、`useVerifyCodeMutation(api)`、`useLogoutMutation(api)`、`useUpdateNameMutation(api)`、`useCreateWorkspaceMutation(api)`：后四个成功后作废 `authKeys.me`。
  - `slugify(name: string): string`：小写，非字母数字的连续字符换成一个连字符，去掉首尾连字符，截到 40 个字符；结果里没有字母数字时返回空串。`deriveIssuePrefix(slug: string): string`、`isValidSlug(s)`、`isValidIssuePrefix(p)`：规则与 Task 6 的服务端函数相同，保留字列表同一份内容。
  - `setCurrentWorkspace(slug: string | null, id: string | null): void`；`getCurrentWorkspaceId(): string | null`；`getCurrentWorkspaceSlug(): string | null`。这是给请求头用的镜像，真正的来源是路由。
  - `StorageAdapter = { getItem, setItem, removeItem }`；`createLastWorkspaceStore(storage: StorageAdapter)`：Zustand 仓库 `{ slug: string | null; setSlug(slug) }`，持久化键 `baton.last-workspace`。
  - `paths`：`login()` → `/login`；`onboarding()` → `/onboarding`；`workspace(slug)` → `/${slug}`；`settingsTokens(slug)` → `/${slug}/settings/tokens`；`cliAuth()` → `/cli-auth`。
  - `parseCliAuthParams(search: string): { port: number; state: string; name: string } | null`：`port` 必须是 1024 到 65535 的整数；`state` 必须匹配 `^[A-Za-z0-9_-]{16,128}$`；`name` 缺失时为 `"CLI"`，截到 60 个字符。任何一项不合规返回 `null`。
  - `cliAuthCallbackUrl(port: number, state: string, token: string, expiresAt: string | null): string`：固定以 `http://127.0.0.1:${port}/callback?` 开头，参数做 URL 编码。

- [ ] **Step 1: 写失败的测试**

```ts
// api.test.ts  (first line: // @vitest-environment node)
test("parseWithFallback returns parsed value when valid")
test("parseWithFallback returns fallback and warns once when invalid")
test("unknown workspace role falls back to member")
test("sendCode returns devCode null when the server omits dev_code")
test("requests send credentials and the workspace header")
test("non-GET requests send the csrf header; GET requests do not")
test("non-2xx with error body throws ApiError with status, code and field")
test("non-2xx with HTML body throws ApiError with code 'unknown'")
test("network failure rejects with ApiError status 0 and code 'network'")

// slug.test.ts
test("slugify")              // "Acme Inc" -> "acme-inc"; "  Go!! Team " -> "go-team"; "我的团队" -> ""; 60 chars -> 40 chars, no trailing hyphen
test("deriveIssuePrefix")    // "acme-inc" -> "ACM"; "go" -> "GO"; "42-labs" -> "LAB"; "123" -> "BAT"
test("isValidSlug rejects reserved words and bad shapes")   // "login", "a", "-ab", "a--b", "Acme" -> false; "acme-inc" -> true
test("isValidIssuePrefix")   // "ACM" true; "A", "1AB", "abc", "ABCDEFGHIJK" false

// platform.test.ts
test("current workspace mirror round-trips and clears")
test("last workspace slug persists through the storage adapter")

// paths.test.ts
test("parseCliAuthParams accepts a valid query")
test("parseCliAuthParams rejects bad ports")      // "80", "70000", "12a4", "8080@evil.com", "", missing
test("parseCliAuthParams rejects bad state")      // too short, contains "/", contains "&"
test("cliAuthCallbackUrl always targets 127.0.0.1 and encodes values")
```

- [ ] **Step 2:** Run: `pnpm install && pnpm --filter @baton/core test` — Expected: FAIL，模块不存在。
- [ ] **Step 3:** 实现。
- [ ] **Step 4:** Run: `pnpm --filter @baton/core test && pnpm typecheck && pnpm lint` — Expected: PASS。
- [ ] **Step 5: Commit** `feat(web): add workspace tooling and core package`

### Task 10: `ui`、`views` 和 Next.js 应用

**Files:**
- Create: `packages/ui/package.json`、`styles/tokens.css`、`components/button.tsx`、`input.tsx`、`field.tsx`、`callout.tsx`、`index.ts`
- Create: `packages/views/package.json`、`vitest.config.ts`、`i18n/zh.ts`、`i18n/index.ts`
- Create: `packages/views/platform/navigation.tsx`、`api-context.tsx`
- Create: `packages/views/auth/login-page.tsx`、`cli-auth-page.tsx`、`auth.test.tsx`、`cli-auth.test.tsx`
- Create: `packages/views/onboarding/onboarding-page.tsx`、`onboarding.test.tsx`
- Create: `packages/views/layout/app-shell.tsx`、`auth-guard.tsx`、`workspace-guard.tsx`、`root-redirect.tsx`、`layout.test.tsx`
- Create: `packages/views/settings/tokens-page.tsx`、`tokens.test.tsx`
- Create: `apps/web/package.json`、`next.config.ts`、`app/layout.tsx`、`app/providers.tsx`、`app/globals.css`、`app/page.tsx`
- Create: `apps/web/app/login/page.tsx`、`app/onboarding/page.tsx`、`app/cli-auth/page.tsx`
- Create: `apps/web/app/[slug]/layout.tsx`、`app/[slug]/page.tsx`、`app/[slug]/settings/tokens/page.tsx`
- Create: `apps/web/platform/navigation.tsx`、`cookies.ts`、`storage.ts`
- Modify: `Makefile`（加 `web-dev`、`up`、`down`、`status`）

**Interfaces:**
- Consumes: Task 9 的全部导出。
- Produces:
  - `@baton/ui`：`Button`（`variant: "primary" | "ghost"`、`loading?: boolean`）、`Input`、`Field`（`label`、`error?`，用 `aria-describedby` 把错误关联到输入框）、`Callout`（`tone: "info" | "warning"`）。颜色、圆角、字号只用 `tokens.css` 里的语义变量。
  - `t(key: keyof typeof zh): string`；`zh.ts` 是唯一放中文文案的地方。
  - `NavigationAdapter = { push(path: string): void; replace(path: string): void; pathname: string; search: string; redirectExternal(url: string): void }`；`NavigationProvider`；`useNavigation()`。
  - `ApiProvider`、`useApi()`。
  - `LoginPage`：第一步填邮箱并点"获取验证码"；成功后进入第二步，显示 6 位验证码输入框。接口返回了 `devCode` 时，在输入框上方用 `Callout` 显示"开发模式，验证码是 888888"（数字取自接口返回值）。可以返回上一步改邮箱，可以重新获取。验证成功后：网址里有 `next` 参数且以 `/` 开头、不以 `//` 开头 → `replace(next)`；否则 `replace("/")`。`401` 时显示统一的错误文案；`403 signup_not_allowed` 时在邮箱下显示"这个邮箱不能注册"；请求期间按钮禁用并显示加载态。
  - `AuthGuard`：读 `me`。`401` → `replace("/login?next=<当前路径和查询>")`；加载中显示占位；其他错误显示错误和重试按钮；成功后渲染 `children`。
  - `RootRedirect`（用在 `/`，在 `AuthGuard` 里面）：没有工作区 → `replace("/onboarding")`；有 → 上次访问的 `slug` 仍在列表里就去它，否则去第一个。
  - `OnboardingPage`（在 `AuthGuard` 里面）：字段姓名（预填当前名字）、工作区名称、网址名、任务编号前缀。网址名随名称用 `slugify` 自动填入，前缀随网址名用 `deriveIssuePrefix` 自动填入；某个字段被用户手动改过之后不再被自动覆盖。名称是中文、`slugify` 得到空串时，网址名留空并提示"请填写英文网址名"。提交前用 `isValidSlug` 和 `isValidIssuePrefix` 做本地校验。提交顺序：名字有变化先 `updateName`，再 `createWorkspace`，成功后 `replace("/<slug>")`。`409 slug_taken` 时在网址名下显示"这个网址名已被占用"；`400` 时按返回的 `field` 显示在对应字段下。
  - `WorkspaceGuard`（接收 `slug`，在 `AuthGuard` 里面）：在 `me.workspaces` 里找这个 `slug`。找到 → 调 `setCurrentWorkspace(slug, id)`、记为上次访问，渲染 `children`；卸载时 `setCurrentWorkspace(null, null)`。找不到 → 显示"没有这个工作区，或者你不是它的成员"和回首页的链接。
  - `AppShell`：左侧栏顶部显示当前工作区名，中间有"API 令牌"入口，底部显示用户名和退出按钮；右侧渲染 `children`。退出后 `replace("/login")`。
  - `TokensPage`：列出令牌（名字、前缀、过期时间、最后使用时间）；新建时填名字、选有效期（30 天、90 天、1 年、永不，默认 90 天）；创建成功后一次性显示完整令牌和复制按钮，并提示关掉后无法再看到；每行可撤销，撤销前确认。
  - `CliAuthPage`（在 `AuthGuard` 里面）：用 `parseCliAuthParams` 解析网址。返回 `null` → 显示"这个授权链接无效"，没有任何按钮会创建令牌。有效 → 显示"命令行（<name>）请求登录你的账号"以及"授权"和"取消"两个按钮。点授权：`createToken({ name: "CLI (<name>)", expiresInDays: 90 })`，成功后 `redirectExternal(cliAuthCallbackUrl(port, state, token, expiresAt))`。点取消：不创建令牌，显示"已取消"。
  - `apps/web`：`next.config.ts` 把 `/api/:path*` 转发到 `BATON_API_URL`（默认 `http://localhost:8080`）。`providers.tsx` 创建 `QueryClient` 和 `ApiClient`，`getCsrfToken` 从 `document.cookie` 读 `baton_csrf`（实现在 `platform/cookies.ts`），`getWorkspaceId` 用 `getCurrentWorkspaceId`。`[slug]/layout.tsx` 用 `AuthGuard` + `WorkspaceGuard` + `AppShell`。`[slug]/page.tsx` 显示一句空状态文案。
  - `make up`：起数据库、执行迁移、后台起服务和网页，日志写到 `.baton-dev/`。`make status` 列出三者是否在运行及端口。`make down` 停服务和网页并停数据库，保留数据。

- [ ] **Step 1: 写失败的测试**（Testing Library；接口在 `useApi` 处用假的 `ApiClient` 注入；导航用假的 `NavigationAdapter`；不 mock `next/*`）

```tsx
// auth.test.tsx
test("requesting a code shows the dev code callout when the api returns one")
test("no dev code callout when the api returns none")
test("verifying navigates to / by default")
test("verifying navigates to a safe next path")          // next=/cli-auth?port=5000&state=... -> that path
test("an unsafe next is ignored")                        // next=//evil.com and next=https://evil.com -> "/"
test("401 shows one generic error and re-enables the button")
test("403 signup_not_allowed shows the message under the email field")
test("the button is disabled while a request is pending")

// onboarding.test.tsx
test("slug and prefix follow the name until edited")
// type "Acme Inc" -> slug "acme-inc", prefix "ACM"; edit slug to "acme" -> prefix "ACM" (from "acme");
// edit prefix to "XY"; change name to "Beta" -> slug stays "acme", prefix stays "XY".
test("a Chinese name leaves the slug empty and asks for one")
test("an invalid slug is rejected locally without calling the api")
test("409 shows 'taken' under the slug field")
test("400 with field issue_prefix shows the error under the prefix field")
test("success updates the name first when it changed, then navigates to /<slug>")

// layout.test.tsx
test("auth guard redirects to /login with next when me returns 401")
test("auth guard shows retry on a 500 and retries on click")
test("root redirect goes to /onboarding when there are no workspaces")
test("root redirect prefers the last visited workspace when it still exists")
test("workspace guard sets and clears the current workspace")
test("workspace guard shows not-found for an unknown slug")
test("shell shows workspace and user names; logout calls the api and navigates to /login")

// tokens.test.tsx
test("creating a token shows the full value once with the default 90 days selected")
test("the list never renders a full token")
test("revoke asks for confirmation before calling the api")

// cli-auth.test.tsx
test("a valid link shows the device name and both buttons")
test("authorize creates a 90-day token named after the device and redirects to 127.0.0.1")
test("cancel creates no token and does not redirect")
test("an invalid port shows the invalid-link message and creates no token")
// search "?port=8080@evil.com&state=aaaaaaaaaaaaaaaa" and "?port=80&state=..." : no authorize button; createToken not called.
test("a failed token creation shows an error and does not redirect")
```

- [ ] **Step 2:** Run: `pnpm install && pnpm --filter @baton/views test` — Expected: FAIL。
- [ ] **Step 3:** 实现 `ui` 和 `views`。
- [ ] **Step 4:** 实现 `apps/web` 和 `Makefile` 的三个目标。
- [ ] **Step 5:** Run: `pnpm test && pnpm typecheck && pnpm lint` — Expected: PASS。
- [ ] **Step 6: 验证** Run: `make db-reset && make up`，浏览器打开 `http://localhost:3000`。Expected: 跳到 `/login`；填邮箱后页面提示验证码 888888；登录后到 `/onboarding`；创建工作区后进入 `/<slug>`，左上角是工作区名；在"API 令牌"里能建一个令牌；退出后回到 `/login`。再 Run: `./server/bin/baton login`，Expected: 浏览器打开授权页，点授权后终端显示登录成功，`./server/bin/baton whoami` 打印名字和工作区。然后 `make down`。
- [ ] **Step 7: Commit** `feat(web): add ui and views packages and the web app`

### Task 11: 端到端冒烟、`make check`、README

**Files:**
- Create: `playwright.config.ts`、`e2e/first-run.spec.ts`、`e2e/cli-login.spec.ts`、`e2e/support/env.ts`
- Create: `README.md`
- Modify: `Makefile`（加 `check`）、根 `package.json`（加 Playwright 依赖）

**Interfaces:**
- `e2e/support/env.ts`：全局 setup 用一个单独的库 `baton_e2e`（每次运行前删掉重建并迁移），在 `18080` 起服务、`13000` 起网页，构建 `server/bin/baton`；全局 teardown 停掉它们。不碰开发用的库和端口。
- `make check`：依次 `make test`、`pnpm typecheck`、`pnpm lint`、`pnpm test`、`pnpm exec playwright test`，任一失败即停。

- [ ] **Step 1: 写失败的测试**

```ts
// first-run.spec.ts
test("first run: log in with the dev code, create a workspace, log out, log back in")
// visit / -> /login; enter email; the page shows 888888; verify -> /onboarding;
// name "Acme Inc" prefills slug "acme-inc" and prefix "ACM"; submit -> /acme-inc with "Acme Inc" visible;
// log out -> /login; log in again -> lands on /acme-inc directly.
test("a wrong code shows the generic error and stays on /login")
test("an unknown workspace slug shows the not-found message")
test("a taken slug shows the error under the slug field")

// cli-login.spec.ts
test("baton login completes through the browser page")
// spawn `baton login` with BATON_HOME in a temp dir and app_url pointing at 13000; read the printed URL;
// open it in the logged-in browser; click authorize; the process exits 0;
// `baton whoami` prints the user's email and "Acme Inc".
```

- [ ] **Step 2:** Run: `pnpm exec playwright test` — Expected: FAIL，全局 setup 不存在。
- [ ] **Step 3:** 实现 `env.ts` 和 `playwright.config.ts`，修掉测试暴露出的问题；每修一处行为，在它所属的那一层补一条测试。
- [ ] **Step 4:** Run: `make check` — Expected: 全部通过。
- [ ] **Step 5:** 写 `README.md`：一句话介绍；前置条件（Docker、Go 1.27、Node 22、pnpm 10）；快速开始（复制 `.env.example`、生成密钥、`make up`、打开网页、用 888888 登录、`make down`）；说明开发模式的固定验证码只能在本机用，以及对外部署要设 `BATON_ENV=production`、此时验证码只出现在服务端日志里；`baton login` 的用法；指向设计文档和 `AGENTS.md` 的链接。
- [ ] **Step 6: Commit** `test: add end-to-end tests and make check`
