# Hive Go 服务端（D1 地基 + D2 垂直切片）

本目录是 `hive-go-rewrite`（见 `openspec/changes/hive-go-rewrite/`）的 Go 实现。

- **D1（已完成）**：模块/配置/数据库连接/全新基线 schema/迁移与 bootstrap 命令/单测。
- **D2（本批交付）**：sqlc 查询管线、Cookie 会话与鉴权中间件、第一条端到端垂直切片
  （`POST /api/auth/login`、`GET /api/auth/me`、`POST /api/auth/logout`、`GET /api/overview`，
  审计与业务同事务 fail-closed）、统一错误体（错误码单源）、OpenAPI 契约漂移门
  （`hive spec emit` / `hive spec check`）、契约文档 `docs/contract.md`。
- 其余 BFF 端点（审计列表、令牌、能力目录、通道健康、用量、SSE、改密等）按
  `docs/contract.md` §5 的骨架在后续切片实现。

> 技术基线来自 `.agents/reports/hive/go-ecosystem-survey/DECISION.md`：
> 薄自研账号域 + huma code-first + pgx/sqlc/goose + cobra，商用许可全部 MIT/BSD/Apache-2.0。
> 本项目**不使用 Codex**（Owner 2026-11-04 裁决），评审走子代理交叉复核。

## 1. 目录结构

```
server/
├─ go.mod / go.sum                    # module github.com/jixoai/fde2e-hive/server（Go 1.26）
├─ sqlc.yaml                          # sqlc 配置（schema 直喂 goose 迁移目录）
├─ api/openapi.json                   # committed OpenAPI 契约（hive spec emit 导出，禁手改）
├─ docs/contract.md                   # BFF 契约文档：原则/端点表/后续端点骨架
├─ cmd/hive/
│  ├─ main.go                         # 单入口：serve / migrate / bootstrap-admin / spec / version
│  └─ spec.go                         # spec emit|check 子命令
├─ cmd/hive-worker/
│  └─ main.go                         # 数据面独立二进制：site / turn（只做进程装配）
├─ internal/
│  ├─ config/                         # 环境变量解析 + 校验 + slog JSON 日志级别
│  ├─ logging/                        # slog JSON handler
│  ├─ db/                             # pgxpool 封装 + goose 迁移 runner（版本表 hive_schema_migrations）
│  │  ├─ queries/                     # sqlc 查询正本（accounts/sessions/audit/capabilities/overview）
│  │  └─ sqlcgen/                     # sqlc 生成物（禁手改；`sqlc generate` 重新生成）
│  ├─ auth/                           # argon2id PHC、密码策略、username 规则
│  ├─ session/                        # 不透明会话：token 铸造/哈希、Cookie、会话解析
│  ├─ audit/                          # 审计写入（同事务、NUL 剔除、IP 收口）+ 人话摘要
│  ├─ humanize/                       # 枚举 → 中文（角色/类型/来源/事件/严重级）+ 相对时间
│  ├─ apierr/                         # 统一错误体 + 错误码单源（OpenAPI enum 派生）
│  ├─ spec/                           # OpenAPI emit/check（漂移门）
│  ├─ bootstrap/                      # bootstrap-admin 领域逻辑（建号/提升/审计同事务）
│  ├─ httpapi/                        # chi + huma：健康探针 + 会话中间件 + 四个 BFF 端点
│  └─ edge/                           # 数据面（D4）
│     ├─ site/                        # 租户站点：Host 解析 + domains 解析/1s 缓存 + stdlib 反代 + 品牌错误页
│     └─ webrtc/                      # TURN：coturn REST 凭证 + 只读配额解析 + peer 限制 + 嵌入式 pion/turn
└─ db/migrations/
   ├─ embed.go                        # go:embed *.sql（单二进制自带迁移）
   └─ 0001_baseline.sql               # 全新基线（greenfield，13 张业务表 + settings）
```

## 2. 依赖版本（`go.mod` 锁定的直接依赖）

| 依赖 | 版本 | 用途 | 许可 |
|---|---|---|---|
| github.com/danielgtaylor/huma/v2 | v2.40.0 | HTTP 声明层 / 请求校验 / OpenAPI 派生 | MIT |
| github.com/go-chi/chi/v5 | v5.5.0 | 路由底座 + 中间件 | MIT |
| github.com/jackc/pgx/v5 | v5.12.0 | 连接池（业务）+ stdlib 驱动（迁移） | MIT |
| github.com/pressly/goose/v3 | v3.30.0 | 迁移 runner（嵌入、单文件单事务、advisory lock） | MIT |
| github.com/spf13/cobra | v1.10.2 | CLI 子命令 | Apache-2.0 |
| golang.org/x/crypto | v0.58.0 | argon2id 原语 | BSD-3 |
| github.com/pion/turn/v5 | v5.1.3 | 嵌入式 TURN/STUN 服务 + REST 认证原语（D4） | MIT |

**D2 未新增任何直接依赖**：会话/审计/错误体/契约门全部用上表件与标准库实现。
D4 只新增 `pion/turn/v5`（传递依赖 pion/logging、pion/stun、pion/transport、pion/dtls、pion/randutil、wlynxg/anet 等，许可均为 MIT/BSD/Apache-2.0）；站点网关完全用标准库，**未引入 Caddy/Traefik**。
sqlc 是**开发期工具**（不进 go.mod）：`GOPROXY=https://goproxy.cn,direct go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1`。
**无 AGPL/SSPL 依赖。**

## 3. 运行方式

```bash
cd server

# 1) 迁移（幂等；版本表 hive_schema_migrations）
DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive \
  go run ./cmd/hive migrate

# 2) 首个管理员（幂等；已存在同名 admin 即跳过；非 admin 同名账号会被提升）
DATABASE_URL=... \
ADMIN_USERNAME=hiveadmin ADMIN_PASSWORD='<>=10 位' ADMIN_DISPLAY_NAME='Hive Admin' \
  go run ./cmd/hive bootstrap-admin

# 3) HTTP 服务（健康探针 + BFF 垂直切片）
DATABASE_URL=... AUTH_SECRET='<>=32 位' HIVE_ENV=development HOST=127.0.0.1 PORT=8804 \
  go run ./cmd/hive serve

# 4) 契约漂移门（见 §7）
go run ./cmd/hive spec emit          # 重生成 server/api/openapi.json（改端点后跑，随提交）
go run ./cmd/hive spec check         # 比对 committed 契约，零差异 exit 0

# 5) 版本
go run ./cmd/hive version
```

登录冒烟（本地 http；生产由 OpenResty 终止 TLS，Cookie 自动带 Secure）：

```bash
curl -s -i -X POST http://127.0.0.1:8804/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"identifier":"hiveadmin","password":"..."}' -c /tmp/hive.jar
curl -s http://127.0.0.1:8804/api/auth/me        -b /tmp/hive.jar
curl -s http://127.0.0.1:8804/api/overview       -b /tmp/hive.jar
curl -s -X POST http://127.0.0.1:8804/api/auth/logout -b /tmp/hive.jar
```

健康探针：

| 路径 | 语义 | 成功 | 失败 |
|---|---|---|---|
| `GET /healthz` | 进程存活 | `200 {"ok":true}` | — |
| `GET /v1/healthz` | 依赖探活（数据库） | `200 {"ok":true}` | `503 {"ok":false}` |

### 3.1 环境变量

沿用现有 Node 服务变量名（`deploy/hive/env.example`、`apps/api/.env.example`），切换时无需重命名：

| 变量 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `DATABASE_URL` | 是 | — | `postgres://` / `postgresql://` |
| `AUTH_SECRET` | serve 必填 | — | ≥32 字符；兼容回退 `BETTER_AUTH_SECRET`。**D2 会话不使用它**——会话令牌是 32B CSPRNG，库里只存 sha256（比签名派生更强）；保留变量供后续服务互联/兼容 |
| `HOST` / `PORT` | 否 | `127.0.0.1:8804` | 监听地址（宿主侧回环） |
| `HIVE_SIGNING_CUSTODY_KEY` | 否 | 回退 `AUTH_SECRET` | 内部设备服务签名密钥加密托管（`service_signing_keys.custody_*_enc`）的 AES-256-GCM 派生主密钥，≥32 字符 |
| `HIVE_SIGNING_CUSTODY_PREVIOUS_KEYS` | 否 | 空 | 逗号分隔的历史托管密钥，仅用于解密轮换前的密文；新写入始终使用当前 key（设置本项时必须同时设置 `HIVE_SIGNING_CUSTODY_KEY`） |
| `HIVE_ENV` | 否 | `development` | 日志环境标签；**也是 Cookie Secure 的开关**：`development` → 不加 Secure（本机 http），其余环境恒加 |
| `SESSION_TTL_HOURS` | 否 | `168` | 会话绝对有效期 |
| `LOG_LEVEL` | 否 | `info` | `debug|info|warn|error` |
| `TRUST_PROXY` | 否 | `false` | 是否信任 X-Forwarded-For（仅经受信 OpenResty 时开；只取最后一段） |
| `WEB_ORIGINS` | 否 | 空 | 逗号分隔 Origin 白名单（后续 CORS 使用） |
| `BETTER_AUTH_ALLOWED_HOSTS` | 否 | 空 | 动态 baseURL 主机白名单（后续） |
| `DB_POOL_MAX` | 否 | `10` | 池上限 |
| `DB_INVITE_POOL_MAX` / `REGISTRATION_CONCURRENCY` | 否 | `2` / `3` | 邀请注册核销专用池 / 建号并发闸（后续切片） |
| `DB_CONNECT_TIMEOUT` | 否 | `5s` | 连接/ping 超时 |
| `SERVICE_SECRET` / `TUNNEL_SERVICE_SECRET` | 否 | 空 | 服务互联 HMAC（后续切片） |
| `TURN_*` / `FRPS_*` | 否 | 见 config.go | TURN 凭证与 frps 集成（后续切片） |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` / `ADMIN_DISPLAY_NAME` | bootstrap-admin | — | 首管输入；密码不落日志 |

签名托管主密钥轮换必须保留旧 key 作为 `HIVE_SIGNING_CUSTODY_PREVIOUS_KEYS`：新 key
写入新密文，旧 key 仍可解密并在下一次受审计 `pull` 时重加密；移除旧 key 后无法解密的
密文会返回 503（fail-closed），不会静默回退到另一把 key。操作步骤：

1. 生成新 key（`openssl rand -hex 32`），设为 `HIVE_SIGNING_CUSTODY_KEY`，把旧 key 加入 `HIVE_SIGNING_CUSTODY_PREVIOUS_KEYS`，重启 API。
2. 让各提供端重新 `hive service key pull`，确认所有托管密文已完成重加密。
3. 从 `HIVE_SIGNING_CUSTODY_PREVIOUS_KEYS` 移除旧 key 并重启；若仍有旧密文，拉取会返回 503，此时把旧 key 放回 `previous keys` 后重试。

## 4. 门（CI / 本地验收）

```bash
cd server
gofmt -l .                          # 输出为空（注意 gofmt 不认 ./... 递归模式）
go build ./...
CGO_ENABLED=0 go build ./...        # 静态编译目标（distroless / 无 libc 依赖）
go vet ./...
go test ./... -count=1
go run ./cmd/hive spec check
```

- `go test ./...` 的 DB 集成用例连 **`hive_go_dev`**（默认
  `postgres://hive:hive@127.0.0.1:15432/hive_go_dev`，绝不碰 Node 的 `hive` 库）。
- 覆盖：`TEST_DATABASE_URL` 存在 → **必须连通**，否则 fail；未设置且默认库不可达 → 显式
  `t.Skip` 并打印跳过原因（无 DB 环境仍可跑纯单测）。
- 测试自动迁移，并清理自己创建的账号/审计行；审计 fail-closed 用**临时触发器注入写失败**验证。

## 5. sqlc 管线（D2 引入）

- 配置：`sqlc.yaml`；schema 直喂 `db/migrations/`（sqlc 官方支持解析 goose 目录、忽略 Down 段）；
  查询正本在 `internal/db/queries/*.sql`；生成物在 `internal/db/sqlcgen/`。
- 生成（在 `server/` 下）：

  ```bash
  GOPROXY=https://goproxy.cn,direct go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1  # 一次性
  sqlc generate
  ```

  当前 14 个查询文件（90 条查询）→ 16 个生成文件、4394 行；`pgx/v5` 驱动、`jsonb → json.RawMessage`、
  可空 → 指针；uuid 统一 `::text` 往返（HTTP 层把 id 当不透明字符串）。
- **纪律：生成物零手改**。改查询改 `.sql`、改 schema 改迁移文件，然后重新 `sqlc generate`；
  生成的常量/类型名（`Queries`、`WithTx`、`*Params`）是应用层唯一入口。
  重跑 `sqlc generate` 必须零 diff（`sha256` 对比生成目录）。
- 动态过滤沿用「NULL-guard 静态 SQL」（审计游标/前缀/账号过滤在一条查询里表达），不引查询构建器。

### 5.1 查询层清单（文件 → 表 → 查询名 → 用途）

| 文件（`internal/db/queries/`） | 表 | 查询 | 用途 |
|---|---|---|---|
| `accounts.sql` | accounts, credentials | `GetAccountByUsername`, `GetAccountByID`, `UsernameExists` | 登录凭据查找 / 会话账号快照 / 注册用户名可用性 |
| `sessions.sql` | sessions, accounts | `InsertSession`, `GetSessionByTokenHash`, `DeleteSessionByTokenHash` | 会话签发/解析/登出 |
| `audit.sql` | audit_events | `InsertAuditEvent`, `ListAuditEvents` | 审计写入（同事务 fail-closed）/ overview 最近活动 |
| `capabilities.sql` | capability_grants, capability_definitions | `ListEffectiveCapabilities` | `/me` 有效能力集（有效/过期派生 + 子账号继承） |
| `overview.sql` | domains, tunnels, api_tokens | `GetAccountResourceCounts` | 工作台三类资源计数 |
| `accounts_admin.sql` | accounts, credentials, sessions, capability_grants, capability_definitions | `ListAccountsAdmin`, `CountAccountsAdmin`, `GetAccountAdminByID`, `CreateAccount`, `BanAccount`, `UnbanAccount`, `DeleteSessionsByAccount`, `DeleteOtherSessionsByAccount`, `GetPasswordCredential`, `UpdatePassword`, `ResetInitialPassword`, `UpdateAccountRole`, `ListSubAccounts`, `CountSubAccounts`, `AcquireSubAccountQuotaLock`, `ListDirectCapabilityGrants`, `ListDirectCapabilityGrantsForAccounts`, `UpsertCapabilityGrants`, `DeleteCapabilityGrantsNotIn`, `DeleteCapabilityGrant` | 管理面账户列表/详情/建号（含子账号）/封禁解禁/改密与重置初始密码/改角色/子账号分页/能力整套替换（单账号与批量读） |
| `domains.sql` | domains, accounts | `ListDomains`, `CountDomains`, `GetDomainByID`, `GetActiveDomainByFQDN`, `CreateDomain`, `ReleaseDomain`, `RevertDomainRelease`, `GetDomainCooldown`, `ListDomainServiceSlugs` | 域名列表/申请/释放/网关补偿/冷却查询/服务名使用分布 |
| `tunnels.sql` | tunnels, accounts | `ListTunnels`, `CountTunnels`, `GetTunnelByID`, `CreateTunnel`, `RevokeTunnel`, `GetTunnelQuotaUsage` | 通道列表（有效状态派生）/详情/创建/吊销/配额计数 |
| `tokens_api.sql` | api_tokens, accounts | `ListAPITokens`, `CountAPITokens`, `CreateAPIToken`, `RevokeAPIToken`, `GetAPITokenByHash`, `TouchAPITokenLastUsed`, `RevokeAllAPITokensForAccount` | PAT 分页/创建/属主吊销/Bearer 校验+账号快照/最近使用/改密全吊销 |
| `invite_registrations.sql` | invite_registrations, invite_registration_redemptions, capability_grants | `ListInviteRegistrations`, `CountInviteRegistrations`, `CreateInviteRegistration`, `GetInviteRegistrationByID`, `RevokeInviteRegistration`, `GetInviteRegistrationByCodeHashForUpdate`, `IncrementInviteRegistrationUsedCount`, `InsertInviteRegistrationRedemption`, `InsertInviteRegistrationGrants` | 邀请注册列表（状态派生）/创建/吊销/`FOR UPDATE` 核销/核销记录/预置能力 |
| `capabilities_catalog.sql` | capability_definitions | `ListCapabilityDefinitions`, `ListCapabilityDefinitionsByGroup`, `GetCapabilityDefinition` | 能力字典（全量/按组/单条） |
| `audit_read.sql` | audit_events | `ListAuditEventsRead`, `GetAuditEventReadByID` | 审计读面：游标 + 账号/类型/操作者/时间过滤 + 详情 |
| `settings.sql` | settings | `GetSetting`, `ListSettings`, `UpsertSetting`, `GetAuthSettings` | 注册策略 / 初始密码 TTL 读写，通用键值读写 |
| `usage.sql` | audit_events | `ListDailyUsageEvents` | 近 N 天用量占位曲线（按日聚合域名/通道/TURN 签发事实，可选按账号过滤；无数据返回空集） |

约定与边界：

- **分页**：`page`（1 起）+ `page_size`，SQL 内计算 `OFFSET`；配套 `Count*` 查询与列表使用完全相同的
  NULL-guard 过滤条件，`total` 与页内容一致。
- **状态派生**：邀请注册（active/revoked/expired/exhausted）、通道（active/expired）、PAT（active/expired/revoked）
  都在 SQL 内派生并作为 `derived_status` / `effective_status` 返回，不依赖清扫任务。
- **凭据**：`api_tokens` / `tunnels` / `invite_registrations` 的读路径永不 SELECT `token_hash` / `code_hash`；
  唯一定位查询是 `GetAPITokenByHash` 与 `GetInviteRegistrationByCodeHashForUpdate`。
- **批量能力**：`UpsertCapabilityGrants` 的 `grants` 是 JSON 数组（`[{slug, source?, expires_at?}]`，
  字段名 snake_case），配合 `DeleteCapabilityGrantsNotIn(keep_slugs)` 实现整套替换；
  `jsonb_to_recordset` 在库内展开，无 SQL 字符串拼接。
- **事务**：需要「业务 + 审计」原子提交时用 `db.WithTx(ctx, pool, func(ctx, q) error)`（`internal/db/tx.go`），
  q 已绑定事务；`AcquireSubAccountQuotaLock` 必须在 `WithTx` 内调用（事务级 advisory lock）。
- **非 DB 配置**：域名服务白名单（`packages/shared/src/site.ts`）、通道配额上限/日限额/默认到期/TLS 端口
  都是部署配置，不属于查询层；数据库只提供已用量（`GetTunnelQuotaUsage`、`ListDomainServiceSlugs`）。

## 6. 会话与鉴权（D2）

- Cookie `hive_session`：32B CSPRNG → base64url（43 字符）；`Path=/; HttpOnly; SameSite=Lax`；
  非 `development` 环境恒带 `Secure`。
- **DB 只存 sha256 hex**（`sessions.token_hash`，库层 CHECK 兜底）；明文只出现在 `Set-Cookie`。
- `sessionMiddleware`：按 Cookie 查库（join accounts）→ 账号快照；`/api/auth/me`、`/api/overview` 必需；
  `/api/auth/logout` 可选（幂等清 Cookie）。封禁账号的存活会话 → 401 `E_ACCOUNT_BANNED`。
- 首登强改密门：`mustChangePassword=true` 时业务端点 403 `E_PASSWORD_CHANGE_REQUIRED`
  （放行 `me`/`logout`，以及后续切片的 `/api/auth/password`）。
- 客户端 IP：默认只信 socket 地址；`TRUST_PROXY=true` 时取 X-Forwarded-For **最后一段**，
  非法值一律落 NULL（绝不写入 `inet` 列）。

## 7. API 契约与 spec 漂移门（D2）

- **单一信源＝Go 代码**（huma 注册 + struct 标签）；`server/api/openapi.json` 是导出产物（committed，禁手改）。
- `hive spec emit` 重生成；`hive spec check` 比对（零差异 exit 0，差异时报首个不一致行）。
  OpenAPI 文档确定性（encoding/json 键排序；连跑两次字节一致，spec 包有测试断言）。
- 与 Node 旧 spec 的关系：`openapi/hive.openapi.json` 属于**仍在生产运行的 Node 服务**，两套并存、
  互不覆盖；切换完成（tasks.md C 段）后 Go 契约成为唯一正本，CLI/前端改为消费
  `server/api/openapi.json`。细节与后续端点骨架见 `docs/contract.md`。

已实现端点：

| 端点 | 说明 |
|---|---|
| `POST /api/auth/login` | 校验 argon2id → 同事务建会话 + `login.ok` 审计 → `Set-Cookie`；失败写 `login.fail`，审计失败即 5xx |
| `GET /api/auth/me` | 账号快照（人话字段 + `technical`）+ 有效能力集（含过期派生与父账号继承）+ 强改密状态 |
| `POST /api/auth/logout` | 同事务删会话 + `logout` 审计；幂等清 Cookie |
| `GET /api/overview` | 一次只读事务聚合：账号摘要 + 域名/通道/令牌计数 + 能力数 + 最近 5 条人话审计 |

## 8. 统一错误体（D2）

```json
{ "code": "E_VALIDATION", "message": "请求参数校验失败", "hint": "请检查输入内容后重试",
  "technical": { "details": [ { "message": "…", "location": "body" } ] } }
```

- `message` 中文人话；`hint`/`action` 可选建议；`technical` 只放技术细节，**绝不回显密码/凭据**。
- `code` 枚举单源＝`internal/apierr/apierr.go` 的 Go 常量；`Error.code.enum` 由 `AllCodes` 写进
  OpenAPI（`apierr` 测试断言「OpenAPI enum == Go 目录」）；新增错误码只改 Go。
- huma 内建校验/路由错误也统一走该体（覆盖 `huma.NewError` / `NewErrorWithContext`），
  请求体校验失败为 **422** `E_VALIDATION`（Node 旧实现是 400，greenfield 下统一为 422）。

## 9. 数据库基线（`db/migrations/0001_baseline.sql`）

greenfield：旧 Node 迁移 `db/migrations/0001–0006` 与 better-auth 引擎表**不进入新库**；
生产切换时旧库废弃重建（Owner 已授权破坏性更新）。所有时间列 `timestamptz`；价格字段永不入 schema。

| 表 | 用途 | 关键约束 / 索引（按查询形状） |
|---|---|---|
| `accounts` | 账号主体（含子账号承载） | username 小写归一 + 格式 CHECK + 唯一；`kind='sub'` ⇔ `parent_id IS NOT NULL`；`(created_at desc)` 控制台列表；`username text_pattern_ops` 前缀搜索；`parent_id` 子账号列表 |
| `credentials` | 密码凭证（PHC） | PK `(account_id, provider)`；PHC 形态 CHECK；`expires_at` 初始密码有效期 |
| `sessions` | 会话（不透明令牌） | `token_hash` sha256 hex CHECK + 唯一；`(account_id, expires_at desc)` 改密全吊销/列表；`expires_at` 清扫 |
| `api_tokens` | 个人 API 令牌 | `token_hash` 唯一 + sha256 CHECK；`scopes text[]` 非空；`(account_id, created_at desc)` 列表；未吊销过期索引 |
| `service_devices` / `private_services` | 设备凭据摘要、分组服务登记与允许调用设备 | 账号/组复合外键；凭据只存 sha256；active 名称部分唯一；设备撤销后提供端会话和服务失效 |
| `service_jobs` / `service_transfers` | 内部服务异步调用、制品摘要、传输计量、执行租约与终态回调 | 任务/领取先写传输记录；下载传输绑定授权请求设备；输入 argv 与回调 header/secret 使用 `AUTH_SECRET` 派生 AES-GCM + AAD 加密；记录 P2P/WS 方式和传输字节数，不存制品内容或价格 |
| `invite_registrations` / `invite_registration_redemptions` | 邀请注册与核销 | `code_hash` 唯一；`used_count <= max_uses`；`(status, created_at desc)` 列表；核销 PK `(invite_registration_id, account_id)` 防重复；`grant_slugs[]` 预置能力 |
| `capability_definitions` / `capability_grants` | 能力目录与授予 | slug 命名空间格式；grant `UNIQUE(account_id, capability_slug)`（整套替换幂等）；`capability_slug` 反查；按账号继承查询走唯一索引前缀 |
| `domains` | 租户域名 | active 部分唯一 `(fqdn)` / `(account_id, service_slug)`；`(account_id, created_at desc)` 列表；`(fqdn, cooldown_until desc) WHERE released` 冷却核查；`status/released_at` 一致性 CHECK |
| `tunnels` | 内网穿透通道 | `token_hash` 唯一 + sha256 CHECK；active 部分唯一 `(subdomain)` / `(account_id, name)`；`(account_id, status, created_at desc)` 控制台；`expires_at` 到期清扫；`status/revoked_at` 一致性 CHECK |
| `turn_leases` | 历史配额租约（**已停用**） | `UNIQUE(account_id, kind, quota_window)`；签发/并发额度已移除，不再写入（表保留仅兼容历史数据） |
| `audit_events` | append-only 审计 | `(account_id, created_at desc, id desc)` 个人流；`(event_type, created_at desc, id desc)` 类型筛选；`(created_at desc, id desc)` 全站游标 |
| `settings` | 运行时配置 | `auth.registration_mode`（`open|invite|closed`）与 `auth.initial_password_ttl_hours`（默认 72）种子行 |

安全不变量（库层兜底）：所有凭据列只存 sha256 hex（CHECK 拒绝明文）；审计 `account_id`
`ON DELETE SET NULL` 保留历史；`meta` 为脱敏后 jsonb；`updated_at` 由应用写入（无隐藏触发器）。

## 10. 迁移与 bootstrap 语义

- **迁移**：goose 嵌入运行（`//go:embed`），版本表 **`hive_schema_migrations`**（与 Node 的
  `schema_migrations` / `*_schema_migrations` 互不干扰），PostgreSQL advisory lock `0x68697665`
  串行化并发 runner，单文件单事务，重跑零变更。

### 内部设备服务（Issue #11）

`hive_encrypted` 密钥由登记设备持有上传权限，同账号同组且持 `services:manage` 的其他设备可拉取。拉取后该提供端可用相同 key ID 注册签名服务，数据库继续约束账号和分组归属。登记设备撤销会同时撤销其托管密钥，并停用引用这些密钥的服务。

迁移 `0033` 还保存设备凭据轮换幂等键摘要，让调用端在响应丢失时取回同一新凭据；数据库不保存明文设备凭据。

`0029_private_services.sql` 建立同账号分组设备、预设服务、异步任务和传输记录。所有服务必须显式授权至少一台调用设备，空 allow-list 不会默认向全组开放。`0030_service_transfer_requester.sql` 将每次下载绑定到提出领取的设备，允许同服务授权范围内的后续设备接续领取。`0031_service_signing_keys.sql` 增加仅保存 SHA-256 证书元数据的签名密钥清单、服务 key ID 绑定和 Android lineage 历史 key ID。 `0032_private_service_review_guards.sql` 停用旧的隐式全组服务，并要求 Android 签名服务持久化有效的应用包名；Android 新服务须使用 `--package-id`，新包轮换以服务端当前包名作比较。`0033_service_credentials_idempotency.sql` 为设备凭据加入 90 天有效期和一小时轮换过渡，增加 job/download 幂等键、有限保留清理索引、transfer requester 的账号/分组/任务复合外键、活动签名指纹唯一索引和 Android lineage 跨提供端校验触发器。重复的旧活动指纹会在建唯一索引前撤销，相关服务会停用，进行中的任务会失败终止。`local_only` 模式下私钥、密钥库口令与 Apple 钥匙串材料留在提供端；仍被活动服务或 lineage 引用的历史密钥不能撤销；密钥轮换在服务存在未完成任务时会被拒绝，审计记录保留轮换前后的 key ID。设备/API 请求仍需 Hive 用户会话或 PAT scope；服务设备另持 `X-Hive-Device` 凭据，Hive 只存凭据摘要。上传和结果领取先尝试 Pion/WebRTC DataChannel，信令连接或 ICE 失败时以同一 transfer ID 回退到受空闲/总时长、最小帧和并发连接额度限制的 WebSocket 中继，授权按固定间隔复核而非逐帧查询数据库。允许的 P2P fallback 状态可被同一授权 transfer 的 WS 重连消费，但完整性错误和过期状态不会重置。两条路径都核对长度和 SHA-256，完整上传后才可受理任务。`0034_service_callbacks_and_key_custody.sql` 补齐 Issue #11 的两项能力：（1）异步任务回调（`webhook` 公网 HTTPS / GitHub `repository_dispatch` 与同账号活跃 HTTP/HTTPS `hive_tunnel`），自定义头与 HMAC 密钥按任务与账号 AAD 加密存储（`callback_headers_enc` / `callback_secret_enc`）且不回传明文，出站拨号强制挂载 `netguard.DialControl` 防 SSRF 并禁用重定向，终态流转（`report`/`failTransfer`/`remove`/`revoke`/`expireJobsBatch`）统一入队并由后台 worker 按退避最多重试 5 次，写入脱敏 `service.job.callback` 审计；（2）Android/Apple 签名密钥加密托管（`custody_mode='hive_encrypted'`），使用 `HIVE_SIGNING_CUSTODY_KEY`（未配置时回退 `AUTH_SECRET`）派生 AES-256-GCM 密钥并绑定账号/分组/密钥 ID/类型/指纹 AAD 存储（原始 PKCS#12 上限 512 KiB，路由上限 1 MiB），仅密钥所属提供端可上传、同账号同组持 `services:manage` 凭据可受审计拉取，密钥或设备撤销时在同一事务中清空密文并重置为 `local_only`。

提供端 argv 在 PostgreSQL 中以 `AUTH_SECRET` 派生的 AES-256-GCM 密文保存，执行租约只存随机令牌摘要并有短时有效期，避免并发订阅重复执行。Hive 负责设备与服务调用链路、终态加密回调投递以及可选的签名密钥加密托管；提供方自己的业务程序（包含 `gh` CLI）仍在本地受限进程树执行。Android 与 Apple 签名命令在提供端调用系统工具；Apple notarization 需要提供端 macOS 钥匙串身份和 `notarytool` profile，并在本地保存提交 ID 以支持重连恢复。
- **bootstrap-admin**：单事务内建号 + 凭证 + 审计（审计写失败整体回滚，fail-closed）。
  新建账号 `role=admin, created_via=internal, must_change_password=false,
  initial_password_expires_at=NULL`；已存在 admin → no-op；已存在非 admin → 提升为 admin
  （**不改写其密码**）。argon2id 参数 `m=19456,t=2,p=1,len=32`（与 Node 基线一致）。

## 11. 测试覆盖（D2）

| 用例 | 断言 |
|---|---|
| 登录/me/登出全链路 | 200 + Cookie 属性；`sessions.token_hash`＝sha256(token) 且非明文（64 hex）；`login.ok`/`logout` 审计（actor/ip/UA/人话 summary）；登出会话立即失效；登出幂等 |
| 登录失败 | 统一 401 `E_INVALID_CREDENTIALS`；未知用户同文案（dummy 校验抗枚举）；写 `login.fail`（`meta.reason`）；无 session/无 Cookie；`{}` → 422 `E_VALIDATION` + technical.details |
| 封禁 | 登录 403 `E_ACCOUNT_BANNED` + 审计；存活会话 401（中间件兜底），无新会话 |
| 强改密 | 登录/me 返回标志；overview 403 `E_PASSWORD_CHANGE_REQUIRED`；logout 放行；初始密码过期 → 403 `E_INITIAL_PASSWORD_EXPIRED` + 审计 |
| 审计 fail-closed | 临时触发器让 `login.ok`/`login.fail` 插入失败 → 登录 500 `E_INTERNAL`、无 session、无审计残留行 |
| me 能力集 | 有效/过期过滤、父账号继承、同名自身覆盖、`expiresAt` 派生 |
| overview 聚合 | 计数（含 released/revoked/expired 排除）、metrics 人话、最近 5 条人话审计、`technical` 子对象 |
| spec 门 | Render 确定性；emit→check 通过；手改文件 → `MismatchError`；committed 文件与当前注册一致 |
| 错误码单源 | OpenAPI `Error.code.enum` == `apierr.AllCodes`（顺序与内容） |
| 纯单测 | session（token/hash/Cookie 属性）、audit（摘要/NUL 剔除/IP 收口）、humanize（枚举/相对时间）、apierr（Write/StatusError） |

## 12. 与 DECISION 的对应

| DECISION 决策 | 落地 |
|---|---|
| huma v2（code-first） | `internal/httpapi` 全部业务操作 + 统一错误模型；`api/openapi.json` 导出 + 漂移门 |
| chi v5 | 路由底座 + RequestID/Recoverer/session/强改密中间件 |
| pgx v5 + sqlc | `internal/db/queries` → `internal/db/sqlcgen`（586 行生成物，零手改） |
| goose v3 | `internal/db/migrate.go`（嵌入 + 独立版本表 + advisory lock） |
| cobra | `cmd/hive` 五个子命令（含 `spec`） |
| x/crypto argon2id + PHC | `internal/auth/password.go`（OWASP 档，PHC 自描述） |
| scs 会话库 | **不引入**：scs pgxstore 存原文 token，与「只存哈希」红线冲突；`internal/session` 自写约 240 行（token/Cookie/解析） |
| 边缘三块（网关/frp/TURN） | 不在 D2（D4+ 按 DECISION 分块实现） |

## 13. 与任务清单的偏差 / 追加（显式记录）

D1 部分的偏差（settings 表、补列、uuid 主键、invite_registrations 状态派生、能力外键、huma schema-link 关闭、
`GET /v1/healthz`、goproxy）见 git 历史与 change 讨论，此处只记 D2 新增：

1. **登出为可选会话**：`/api/auth/logout` 不要求有效会话（无会话也 200 并清 Cookie）——
   产品语义幂等，且封禁/过期用户仍能登出；有会话时删行 + 审计同事务。
2. **请求体校验返回 422**（huma 默认），统一错误码 `E_VALIDATION`；Node 旧实现是 400。
3. **会话 Cookie 名 `hive_session`**（Node 用 better-auth 默认名）；greenfield 下重新取名，前端切换时同步。
4. **登录限流暂未实现**（Node 有 IP+用户名双档滑动窗口）。本切片未含限流中间件；
   accounts spec 的「登录有限流」要求在后续切片（orchestrator 已记录），当前以审计留痕兜底。
5. **AUTH_SECRET 未参与会话实现**：32B 随机令牌 + sha256 存储已满足「高熵 + 只存哈希」；
   保留变量用于后续服务互联/兼容，切换 Node 后视需要取舍。
6. **`sessions.ip` 读回带 `/32`**：pgx 以 prefix 编码 inet，PostgreSQL 原样存储；审计写入前经
   `netip` 归一。属技术细节，不影响语义。
7. **审计 summary 由写入方生成**（`audit.Summary(eventType, reason)`），列表/总览直接渲染，
   前端不再猜事件含义（对齐 console-ux-v2 §7「审计摘要由后端给」）。
8. **spec 门的 committed 产物位置**＝`server/api/openapi.json`（旧 Node spec 仍在
   `openapi/hive.openapi.json`；切换后 Go 文件为正本，见 docs/contract.md §6）。

## 14. 为什么 Node 服务还没删

`apps/api`、`apps/site-worker`、`apps/tunnel-worker`、`apps/webrtc-worker` 与
`db/migrations/0001–0006` **仍在生产运行**（4 个镜像 + PostgreSQL）。本 change 的目标是
「先并行建成 Go 实现 → staging E2E/压测 → 生产一次性替换 → 删除 Node」，删除动作在
`tasks.md` 的 **C2/C3**（新镜像上线、新库初始化后）执行。在那之前：

- 本目录**不改** `apps/**`、`db/migrations/**`、`openapi/hive.openapi.json`；
- 旧 Node 迁移与 Go 基线使用不同版本表，可在同一 PostgreSQL 实例共存而不互相污染；
- 生产回滚路径＝回滚 compose 到旧镜像 + 保留一周的旧库快照（仅保险，不作业务依赖）。

## 15. 数据面（site / turn / tunnel，D4+D5）

`cmd/hive-worker` 是**独立的数据面二进制**（`cmd/hive` 不动）；生产用 `dataplane` 子命令把
site 反代、TURN、frps 插件跑在**一个进程**里（实测 idle RSS 17.1MiB）；`site` / `turn` / `tunnel`
单角色子命令保留给隔离调试。业务在 `internal/edge/{site,webrtc,tunnel}`。配置优先级：
**内置默认 < 环境变量 < `--config` JSON < 显式 flag**。

```bash
# 生产（compose 使用）
DATABASE_URL=… TURN_SECRET=… TURN_EXTERNAL_IP=… FRPS_PLUGIN_SECRET=… \
  go run ./cmd/hive-worker dataplane
```

### 15.1 site（租户站点反代）

```bash
DATABASE_URL=postgres://… SITE_CHANNEL_TARGET=http://127.0.0.1:18080 \
  go run ./cmd/hive-worker site --addr 127.0.0.1:15440
```

| 环境变量 / flag | 默认 | 说明 |
|---|---|---|
| `HOST` + `PORT` / `--addr` | `127.0.0.1:15440` | 监听地址（生产由 OpenResty 反代） |
| `DATABASE_URL` / `--database-url` | —（必填） | 只读 `domains` / `accounts` |
| `SITE_CHANNEL_TARGET` / `--channel-target` | `http://127.0.0.1:18080` | channel 域名的 frps vhost 目标 |
| `SITE_ROUTES_CACHE_TTL_MS` / `--cache-ttl` | `1000ms`（0＝关缓存） | 路由缓存 TTL（正/负缓存同 TTL） |
| `UPSTREAM_TIMEOUT_MS` / `--upstream-timeout` | `30000ms` | 上游连接 + 响应头超时（**不限制**响应体/SSE/WebSocket） |
| `SITE_ALLOW_PRIVATE_UPSTREAMS` / `--allow-private-upstreams` | `false` | 放开 upstream 目标的私网/回环限制（**仅本地测试/特殊部署；生产禁止开启**，开启时启动日志 warn） |
| `HTTP_SHUTDOWN_TIMEOUT` / `--shutdown-timeout` | `10s` | 优雅关闭预算 |
| `LOG_LEVEL` / `--log-level` | `info` | slog JSON 日志级别 |

行为（与 `apps/site-worker` 对齐）：

- Host 必须是 `<service>-<username>.site.fde2e.com`（小写归一、去端口/尾点；service 白名单、username
  规则与保留字同 `packages/shared/src/site.ts`）。非法 Host → 品牌化 404，**不查库、不发上游**。
- 解析：`domains`（`status='active'`）join `accounts`；账号被 ban → 同样品牌化 404。
  `kind='channel'` → 目标为 `SITE_CHANNEL_TARGET`（frps vhost；`domains.target` 对 channel 恒 NULL，
  0002 迁移的 CHECK 约束），**原始站点 Host 原样透传**（frps 按 Host 选 proxy）；
  `kind='upstream'` → 目标为 `domains.target`（必填）；目标为空/非法 → 品牌化 502「上游配置异常」。
- 安全出口（SSRF）：`kind='upstream'` 的目标是用户输入，一律不可信——请求期拒绝字面
  loopback/RFC1918/链路本地（含 `169.254.169.254`）/ULA/CGNAT/unspecified/multicast 地址；
  DNS 在**每次拨号时**重新解析，任一结果命中内网即拒绝，并直接拨解析出的 IP（防 DNS rebinding）；
  `kind='channel'` 的目标来自 `SITE_CHANNEL_TARGET`（运营方配置），允许 compose 内网地址。
  运行时命中内网 → 品牌化 403，响应不包含任何内部地址。
- 路径安全：`buildTargetURL` 对 target base path 与入站 path 逐段校验，`.`/`..`、反斜杠、
  控制字符及其编码（`%2e%2e`、`%252e%252e`）变体 → 品牌化 400，不发起上游请求。
- 缓存：1s TTL、正/负缓存；`Cache.Invalidate(host)` / `InvalidateAll()` 是写侧失效钩子；**错误不缓存**。
- 反代：`httputil.ReverseProxy`（标准库），保留 method/path/query/body 流式；`X-Forwarded-For` =
  入站 XFF + socket IP（空则 `unknown`）、`X-Forwarded-Host` = 原始 Host（含端口）、
  `X-Forwarded-Proto` = 入站值或 `http`、`X-Request-ID`（UUIDv4）、响应 `X-Site-Route-Version`；
  不跟随重定向；upstream 响应剥 `content-encoding/content-length`（Node fetch 语义），channel 保留；
  **额外支持 Connection/Upgrade（WebSocket）**——Node channel 手工代理的已知缺口。
  不再设置请求级总超时（`UPSTREAM_TIMEOUT_MS` 只约束连接/响应头），SSE 与 WebSocket 可长期
  保持（`FlushInterval=-1` 即时 flush；反向代理默认透传 Upgrade/Connection）。
- 错误：上游不可达 502、超时 504、内部异常 500，均为品牌化错误页；页面字节与 Node 版**逐字一致**
  （`internal/edge/site/testdata/` 由 Node `page.ts` 生成，测试断言 byte equality）。
- `GET /healthz` → `{"ok":true}`（与 Node 相同）。**不含管理 API**：`/api/routes` 等写操作属于控制面。

### 15.2 turn（嵌入式 TURN/STUN）

```bash
TURN_SECRET=… TURN_EXTERNAL_IP=<公网IP> \
  go run ./cmd/hive-worker turn --listen-ip 0.0.0.0 --port 3479
```

| 环境变量 / flag | 默认 | 说明 |
|---|---|---|
| `TURN_LISTEN_IP` / `--listen-ip` | `0.0.0.0` | TURN UDP/TCP 监听地址 |
| `TURN_PORT` / `--port` | `3479` | TURN 端口（测试可传 0 由内核分配） |
| `TURN_REALM` / `--realm` | `fde2e.com` | TURN realm |
| `TURN_SECRET` / `--secret` | —（与静态凭证二选一） | coturn `static-auth-secret`（≥16 字符） |
| `TURN_STATIC_USERNAME` / `TURN_STATIC_PASSWORD` | 空 | 可选长期静态凭证（运维/测试） |
| `TURN_EXTERNAL_IP` / `--external-ip` | 空 | 回给客户端的 relay 地址；监听通配地址时必填 |
| `TURN_RELAY_MIN_PORT` / `TURN_RELAY_MAX_PORT` | `49310` / `49350` | relay UDP 端口段 |
| `TURN_DISABLE_TCP` / `--disable-tcp` | `false` | 关闭 TCP 监听（UDP 仍在） |
| `TURN_ALLOW_PRIVATE_PEERS` / `--allow-private-peers` | `false` | 放行 RFC1918/ULA peer |
| `TURN_ALLOW_LOOPBACK_PEERS` / `--allow-loopback-peers` | `false` | 放行回环 peer |
| `TURN_ALLOWED_PEERS` / `TURN_DENIED_PEERS` | 空 | CIDR 列表（逗号分隔）；allow 覆盖默认拒绝，deny 最高优先 |
| `LOG_LEVEL` / `--log-level` | `warn` | pion 日志级别（debug/info/warn/error/disabled） |

凭证公式与 coturn `use-auth-secret` 逐字等价：

```
username   = "<expiry-unix-seconds>:<sub>"
credential = base64(HMAC-SHA1(TURN_SECRET, username))
```

- `webrtc.Mint` / `webrtc.Validate` 是公式的单点实现；黄金样例（正常/过期/未知账号三组）由 Node 版生成后固化在测试里。
- 签发编排在控制面（`hive serve`）：账号状态与 `turn_credentials` 生命周期（长凭证复用/吊销）在
  `httpapi` 内同事务完成；**签发不限次数**，账号 `turn_bandwidth_kbps` 预留＋共享令牌桶是唯一限制
  （数据面在每 relay socket 上按桶限速）。封禁 403、TURN 预留带宽不可用 409。
- 数据面 `QuotaHandler` 不设并发 allocation 上限（pion 默认全放行），带宽桶负责限速/背压。
- peer 限制（pion 默认全放行的安全红线）：默认拒绝回环、私网/ULA、链路本地、组播、未指定、CGNAT、
  基准/文档段；`Allowed` 显式放行优先于默认拒绝，`Denied` 最高优先。
- 优雅关闭：SIGINT/SIGTERM → 关闭 TURN 监听；客户端 `Refresh(lifetime=0)` 会释放 relay 端口。
- `webrtc.ProbeSTUN` 提供 RFC 5389 Binding 探针（不分配、不占 relay 资源），供健康检查使用。

### 15.3 与 Node 实现的等价性证据

| 维度 | 证据 |
|---|---|
| 错误页字节 | `internal/edge/site/testdata/*.html` 由 `apps/site-worker/src/page.ts` 直接渲染生成；`page_test.go` 断言逐字节相等（含 HTML 转义与空白） |
| REST 凭证 | Node 冻结向量（`now=1760000000000ms, ttl=3600, sub=u_demo` → `1760003600:u_demo` + 同一 base64 HMAC）；过期/未知账号凭据同样由 Node 生成后固化 |
| 代理语义 | 测试断言 method/path/query/body、Host 改写（upstream）与 Host 保真（channel）、XFF/XFH/XFP/X-Request-ID/X-Site-Route-Version、hop-by-hop 过滤、5xx 透传、502/504 品牌页 |
| 缓存 | 正/负缓存 TTL、到期刷新、`Invalidate` 即时失效、TTL=0 关闭、错误不缓存（含网关端到端用例） |
| TURN 数据面 | 真回环 Allocate（REST 凭证/静态凭证）、过期凭证与错误密码拒绝、Close 释放监听端口、Allocate 释放 relay 端口、STUN 探针可达 |

**有意差异**（greenfield 决策，非回归）：

1. **WebSocket/Upgrade 现在可用**：stdlib 反代原生支持；Node channel 代理过滤了 `upgrade`。
2. **封禁账号不再提供站点**：Node 网关只看 `site_routes`，不看账号状态；Go 版 join `accounts.status`。
3. **channel 目标改为配置单源**：Node 把 channel 的 frps vhost 注册进 `site_routes.target`；Go 基线
   `domains.target` 只存 upstream（0002 CHECK 强制 channel 为 NULL），channel 目标统一取 `SITE_CHANNEL_TARGET`。
4. **TURN 限制只看带宽**：Node 的日签发额度/并发凭证额度已按产品裁决移除；Go 版以
   `accounts.turn_bandwidth_kbps` 预留＋共享令牌桶为唯一限制，签发不限次数。
5. **未知账号**：Go 版明确拒绝（Node 会隐式 `INSERT usage_quotas`）；建档/配额是控制面写操作。
6. `X-Site-Route-Version` 恒为 `0`（基线无 version 列；保留响应头便于排障）。

### 15.4 未纳入本切片（后续）

- **frps server plugin（tunnel 数据面）**：不在本次 site/turn 范围，按 `tasks.md` I5 单独实现。
- **TURN 并发 allocation 配额**：不做（2026-11-12 裁决）——带宽是唯一限制，`QuotaHandler` 不接线，
  分配个数不限。
- **TURN TLS/DTLS**：生产 coturn 以 `--no-tls` 运行、HTTP TLS 由 OpenResty 终止，暂不实现。
- **管理/审计 HTTP API**（`/api/routes`、`/v1/admin/*`、`/v1/ice`）：属于控制面（`hive serve`）。
- **指标/Prometheus**：未接入。

测试聚焦命令：

```bash
cd server
go test ./internal/edge/... ./cmd/hive-worker/... -count=1
```
