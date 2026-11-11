# Hive Go 服务端（D1 平台地基）

本目录是 `hive-go-rewrite`（见 `openspec/changes/hive-go-rewrite/`）的 Go 实现起点。
**D1 只交付平台地基**：模块/配置/数据库连接/全新基线 schema/迁移与 bootstrap 命令/单测。
业务 API（BFF 端点、会话中间件、能力派生、审计读写面、SSE、边缘网关）由 D2 在其上实现。

> 技术基线来自 `.agents/reports/hive/go-ecosystem-survey/DECISION.md`：
> 薄自研账号域 + huma code-first + pgx/sqlc/goose + cobra，商用许可全部 MIT/BSD/Apache-2.0。
> 本项目**不使用 Codex**（Owner 2026-11-04 裁决），评审走子代理交叉复核。

## 1. 目录结构

```
server/
├─ go.mod / go.sum                    # module github.com/jixoai/fde2e-hive/server（Go 1.26）
├─ cmd/hive/main.go                   # 单入口多子命令：serve / migrate / bootstrap-admin / version
├─ internal/
│  ├─ config/                         # 环境变量解析 + 校验 + slog JSON 日志级别
│  ├─ logging/                        # slog JSON handler
│  ├─ db/                             # pgxpool 封装 + goose 迁移 runner（版本表 hive_schema_migrations）
│  ├─ auth/                           # argon2id PHC 哈希/校验、密码策略、username 规则（含保留字）
│  ├─ bootstrap/                      # bootstrap-admin 领域逻辑（建号/提升/审计同事务）
│  └─ httpapi/                        # chi + huma 骨架：/healthz、/v1/healthz（业务端点留给 D2）
└─ db/migrations/
   ├─ embed.go                        # go:embed *.sql（单二进制自带迁移）
   └─ 0001_baseline.sql               # 全新基线（greenfield，13 张业务表 + settings）
```

## 2. 依赖版本（`go.mod` 锁定的直接依赖）

| 依赖 | 版本 | 用途 | 许可 |
|---|---|---|---|
| github.com/danielgtaylor/huma/v2 | v2.40.0 | HTTP 声明层 / OpenAPI 派生（D2 业务端点） | MIT |
| github.com/go-chi/chi/v5 | v5.5.0 | 路由底座 | MIT |
| github.com/jackc/pgx/v5 | v5.12.0 | 连接池（业务）+ stdlib 驱动（迁移） | MIT |
| github.com/pressly/goose/v3 | v3.30.0 | 迁移 runner（嵌入、单文件单事务、advisory lock） | MIT |
| github.com/spf13/cobra | v1.10.2 | CLI 子命令 | Apache-2.0 |
| golang.org/x/crypto | v0.58.0 | argon2id 原语 | BSD-3 |

间接依赖（pgx 子包、goose retry/interpolate、pflag、x/sys、x/text 等）见 `go.sum`。
**无 AGPL/SSPL 依赖**。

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

# 3) HTTP 骨架（D1 只有健康探针）
DATABASE_URL=... AUTH_SECRET='<>=32 位>' HOST=127.0.0.1 PORT=8804 \
  go run ./cmd/hive serve

# 4) 版本
go run ./cmd/hive version
```

健康探针：

| 路径 | 语义 | 成功 | 失败 |
|---|---|---|---|
| `GET /healthz` | 进程存活 | `200 {"ok":true}` | — |
| `GET /v1/healthz` | 依赖探活（数据库） | `200 {"ok":true}` | `503 {"ok":false}` |

`serve` 启动前会校验 `AUTH_SECRET`（≥32 字符）；`migrate` / `bootstrap-admin` 只需要
`DATABASE_URL`。

### 3.1 环境变量

沿用现有 Node 服务变量名（`deploy/hive/env.example`、`apps/api/.env.example`），切换时无需重命名：

| 变量 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `DATABASE_URL` | 是 | — | `postgres://` / `postgresql://` |
| `AUTH_SECRET` | serve 必填 | — | ≥32 字符；兼容回退 `BETTER_AUTH_SECRET`（Node 下线后移除） |
| `HOST` / `PORT` | 否 | `127.0.0.1:8804` | 监听地址（宿主侧回环） |
| `HIVE_ENV` | 否 | `development` | 日志环境标签 |
| `LOG_LEVEL` | 否 | `info` | `debug|info|warn|error` |
| `WEB_ORIGINS` | 否 | 空 | 逗号分隔 Origin 白名单（D2 CORS 使用） |
| `BETTER_AUTH_ALLOWED_HOSTS` | 否 | 空 | 动态 baseURL 主机白名单（D2） |
| `SESSION_TTL_HOURS` | 否 | `168` | 会话绝对有效期 |
| `DB_POOL_MAX` | 否 | `10` | 池上限 |
| `DB_INVITE_POOL_MAX` | 否 | `2` | 邀请核销专用池（D2 使用） |
| `REGISTRATION_CONCURRENCY` | 否 | `3` | 建号并发闸（D2 使用） |
| `DB_CONNECT_TIMEOUT` | 否 | `5s` | 连接/ping 超时 |
| `SERVICE_SECRET` | 否 | 空 | 服务互联 HMAC（api ↔ site/webrtc）；未配置时 D2 对应接口 503 |
| `TUNNEL_SERVICE_SECRET` | 否 | 空 | hive ↔ tunnel 数据面 HMAC |
| `TURN_SECRET` / `TURN_REALM` / `TURN_HOST` / `TURN_PORT` / `TURN_EXTERNAL_IP` | 否 | `-` / `fde2e.com` / 空 / `3479` / 空 | TURN 凭证签发 |
| `TURN_TOTAL_QUOTA` / `TURN_USER_QUOTA` | 否 | `500` / `12` | TURN 配额上限 |
| `FRPS_PLUGIN_SECRET` | 否 | 空 | frps server plugin 路径秘密 |
| `FRPS_SUBDOMAIN_HOST` | 否 | `site.fde2e.com` | 通道子域根 |
| `TUNNEL_FRPS_SERVER_ADDR` / `_PORT` | 否 | `tunnel.fde2e.com` / `13790` | 给用户 frpc 的连接信息 |
| `TRUST_PROXY` | 否 | `false` | 是否信任 X-Forwarded-For（仅经受信 OpenResty 时开） |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` / `ADMIN_DISPLAY_NAME` | bootstrap-admin | — | 首管输入；密码不落日志 |

## 4. 门（CI / 本地验收）

```bash
cd server
CGO_ENABLED=0 go build ./...   # 静态编译目标（distroless / 无 libc 依赖）
go vet ./...
go test ./...
```

- `go test ./...` 的 DB 集成用例连 **`hive_go_dev`**（默认
  `postgres://hive:hive@127.0.0.1:15432/hive_go_dev`，绝不碰 Node 的 `hive` 库）。
- 覆盖：`TEST_DATABASE_URL` 存在 → **必须连通**，否则 fail；未设置且默认库不可达 → 显式
  `t.Skip` 并打印跳过原因（无 DB 环境仍可跑纯单测）。
- 测试会自动执行迁移，并在结束时清理自己创建的账号/审计行。

## 5. 数据库基线（`db/migrations/0001_baseline.sql`）

greenfield：旧 Node 迁移 `db/migrations/0001–0006` 与 better-auth 引擎表**不进入新库**；
生产切换时旧库废弃重建（Owner 已授权破坏性更新）。所有时间列 `timestamptz`；价格字段永不入 schema。

| 表 | 用途 | 关键约束 / 索引（按查询形状） |
|---|---|---|
| `accounts` | 账号主体（含子账号承载） | username 小写归一 + 格式 CHECK + 唯一；`kind='sub'` ⇔ `parent_id IS NOT NULL`；`(created_at desc)` 控制台列表；`username text_pattern_ops` 前缀搜索；`parent_id` 子账号列表 |
| `credentials` | 密码凭证（PHC） | PK `(account_id, provider)`；PHC 形态 CHECK；`expires_at` 初始密码有效期 |
| `sessions` | 会话（不透明令牌） | `token_hash` sha256 hex CHECK + 唯一；`(account_id, expires_at desc)` 改密全吊销/列表；`expires_at` 清扫 |
| `api_tokens` | 个人 API 令牌 | `token_hash` 唯一 + sha256 CHECK；`scopes text[]` 非空；`(account_id, created_at desc)` 列表；未吊销过期索引 |
| `invites` / `invite_redemptions` | 邀请码与核销 | `code_hash` 唯一；`used_count <= max_uses`；`(status, created_at desc)` 列表；核销 PK `(invite_id, account_id)` 防重复；`grant_slugs[]` 预置能力 |
| `capability_definitions` / `capability_grants` | 能力目录与授予 | slug 命名空间格式；grant `UNIQUE(account_id, capability_slug)`（整套替换幂等）；`capability_slug` 反查；按账号继承查询走唯一索引前缀 |
| `domains` | 租户域名 | active 部分唯一 `(fqdn)` / `(account_id, service_slug)`；`(account_id, created_at desc)` 列表；`(fqdn, cooldown_until desc) WHERE released` 冷却核查；`status/released_at` 一致性 CHECK |
| `tunnels` | 内网穿透通道 | `token_hash` 唯一 + sha256 CHECK；active 部分唯一 `(subdomain)` / `(account_id, name)`；`(account_id, status, created_at desc)` 控制台；`expires_at` 到期清扫；`status/revoked_at` 一致性 CHECK |
| `turn_leases` | TURN 配额租约 | `UNIQUE(account_id, kind, quota_window)`（日桶 upsert / 并发租约）；`expires_at` 清扫 |
| `audit_events` | append-only 审计 | `(account_id, created_at desc, id desc)` 个人流；`(event_type, created_at desc, id desc)` 类型筛选；`(created_at desc, id desc)` admin 全站游标 |
| `settings` | 运行时配置 | `auth.registration_mode`（`open|invite|closed`）与 `auth.initial_password_ttl_hours`（默认 72）种子行 |

安全不变量（库层兜底）：所有凭据列只存 sha256 hex（CHECK 拒绝明文）；审计 `account_id`
`ON DELETE SET NULL` 保留历史；`meta` 为脱敏后 jsonb；`updated_at` 由应用写入（无隐藏触发器）。

## 6. 迁移与 bootstrap 语义

- **迁移**：goose 嵌入运行（`//go:embed`），版本表 **`hive_schema_migrations`**（与 Node 的
  `schema_migrations` / `*_schema_migrations` 互不干扰），PostgreSQL advisory lock
  `0x68697665`（"hive"）串行化并发 runner，单文件单事务，重跑零变更。
- **bootstrap-admin**：单事务内建号 + 凭证 + 审计（审计写失败整体回滚，fail-closed）。
  新建账号 `role=admin, created_via=internal, must_change_password=false,
  initial_password_expires_at=NULL`；已存在 admin → no-op；已存在非 admin → 提升为 admin
  （**不改写其密码**）。argon2id 参数 `m=19456,t=2,p=1,len=32`（与 Node 基线一致），
  PHC 串 `$argon2id$v=19$m=19456,t=2,p=1$...`；明文不落日志/响应。

## 7. 与 DECISION 的对应

| DECISION 决策 | D1 落地 |
|---|---|
| huma v2（code-first） | `internal/httpapi` 已用 humachi 挂载并注册健康操作；D2 增业务操作 |
| chi v5 | 路由底座 + RequestID/Recoverer |
| pgx v5 | `internal/db` 连接池（`pgxpool`）+ stdlib 驱动跑迁移 |
| goose v3 | `internal/db/migrate.go`（嵌入 + 独立版本表 + advisory lock） |
| cobra | `cmd/hive` 四子命令 |
| x/crypto argon2id + PHC | `internal/auth/password.go`（OWASP 档，PHC 自描述） |
| sqlc | **D1 未引入**：无业务查询；schema 采用 goose 目录，D2 可直接 `sqlc generate`（sqlc 官方解析 goose 目录） |
| scs 会话库 | **D1 未引入**：D2 再定。注意 scs `pgxstore` 存原文 token，与「只存哈希」红线冲突，需自写 Store 或自写解析（AUTH 调查已注明） |
| 边缘三块（网关/frp/TURN） | 不在 D1（D4+ 按 DECISION 分块实现） |

## 8. 与任务清单的偏差 / 追加（显式记录）

1. **`settings` 表**：任务表清单未列，但 `accounts` spec 要求「注册策略可由管理员读写」
   且初始密码有效期可配；作为 REQUIREMENTS 驱动的补充落库（含两行种子）。
2. **在任务列出的列之外补的列**（都有明确用途）：`credentials.created_at/updated_at`、
   `invites.grant_slugs[]`（邀请预置能力，accounts spec 要求）、`invite_redemptions.ip`、
   `domains.released_at/released_by`（释放语义与审计）、`tunnels.revoked_at`（吊销时间）、
   `turn_leases.created_at/updated_at`、`capability_definitions.created_at/updated_at`。
3. **id 形态**：业务主键用 `uuid`（`gen_random_uuid()`），审计用 `bigint GENERATED ALWAYS AS
   IDENTITY`（等价 bigserial）。greenfield 下不兼容 Node 的 text id，切换时按新库重建。
4. **`invites.status`** 只有 `active|revoked`；「已过期/已用尽」由 `expires_at` /
   `used_count >= max_uses` 派生（避免状态机与时间竞争双写）。
5. **`capability_grants.capability_slug` 外键**到 `capability_definitions`：管理员授予新能力时
   需先 upsert 目录行（D2 的 admin API 负责），保证能力目录单源。
6. **huma schema-link 关闭**（`CreateHooks = nil`）：默认 hook 会往每个响应体注入 `$schema`，
   而健康契约要求精确 `{"ok":true|false}`；OpenAPI 文档仍由 huma 生成。
7. **追加 `GET /v1/healthz`**：REQUIREMENTS 非功能项要求「健康探针（含 DB 连通）」，与
   `/healthz`（进程存活）分离，语义对齐既有 auth-worker spec。
8. **goproxy**：本机 `proxy.golang.org` 被网络策略阻断，拉依赖时使用
   `GOPROXY=https://goproxy.cn,direct`；`go.mod/go.sum` 的校验和仍由 sum.golang.org 体系校验。

## 9. 为什么 Node 服务还没删

`apps/api`、`apps/site-worker`、`apps/tunnel-worker`、`apps/webrtc-worker` 与
`db/migrations/0001–0006` **仍在生产运行**（4 个镜像 + PostgreSQL）。本 change 的目标是
「先并行建成 Go 实现 → staging E2E/压测 → 生产一次性替换 → 删除 Node」，删除动作在
`tasks.md` 的 **C2/C3**（新镜像上线、新库初始化后）执行。在那之前：

- 本目录**不改** `apps/**`、`db/migrations/**`、`openapi/hive.openapi.json`；
- 旧 Node 迁移与 Go 基线使用不同版本表，可在同一 PostgreSQL 实例共存而不互相污染；
- 生产回滚路径＝回滚 compose 到旧镜像 + 保留一周的旧库快照（仅保险，不作业务依赖）。
