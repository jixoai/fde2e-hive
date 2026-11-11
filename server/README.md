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
│  └─ httpapi/                        # chi + huma：健康探针 + 会话中间件 + 四个 BFF 端点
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

**D2 未新增任何直接依赖**：会话/审计/错误体/契约门全部用上表件与标准库实现。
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
  -d '{"username":"hiveadmin","password":"..."}' -c /tmp/hive.jar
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
| `HIVE_ENV` | 否 | `development` | 日志环境标签；**也是 Cookie Secure 的开关**：`development` → 不加 Secure（本机 http），其余环境恒加 |
| `SESSION_TTL_HOURS` | 否 | `168` | 会话绝对有效期 |
| `LOG_LEVEL` | 否 | `info` | `debug|info|warn|error` |
| `TRUST_PROXY` | 否 | `false` | 是否信任 X-Forwarded-For（仅经受信 OpenResty 时开；只取最后一段） |
| `WEB_ORIGINS` | 否 | 空 | 逗号分隔 Origin 白名单（后续 CORS 使用） |
| `BETTER_AUTH_ALLOWED_HOSTS` | 否 | 空 | 动态 baseURL 主机白名单（后续） |
| `DB_POOL_MAX` | 否 | `10` | 池上限 |
| `DB_INVITE_POOL_MAX` / `REGISTRATION_CONCURRENCY` | 否 | `2` / `3` | 邀请核销专用池 / 建号并发闸（后续切片） |
| `DB_CONNECT_TIMEOUT` | 否 | `5s` | 连接/ping 超时 |
| `SERVICE_SECRET` / `TUNNEL_SERVICE_SECRET` | 否 | 空 | 服务互联 HMAC（后续切片） |
| `TURN_*` / `FRPS_*` | 否 | 见 config.go | TURN 凭证与 frps 集成（后续切片） |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` / `ADMIN_DISPLAY_NAME` | bootstrap-admin | — | 首管输入；密码不落日志 |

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

  本批 5 个查询文件（10 条查询）→ 7 个生成文件、586 行；`pgx/v5` 驱动、`jsonb → json.RawMessage`、
  可空 → 指针；uuid 统一 `::text` 往返（HTTP 层把 id 当不透明字符串）。
- **纪律：生成物零手改**。改查询改 `.sql`、改 schema 改迁移文件，然后重新 `sqlc generate`；
  生成的常量/类型名（`Queries`、`WithTx`、`*Params`）是应用层唯一入口。
- 动态过滤沿用「NULL-guard 静态 SQL」（审计游标/前缀/账号过滤在一条查询里表达），不引查询构建器。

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
| `invites` / `invite_redemptions` | 邀请码与核销 | `code_hash` 唯一；`used_count <= max_uses`；`(status, created_at desc)` 列表；核销 PK `(invite_id, account_id)` 防重复；`grant_slugs[]` 预置能力 |
| `capability_definitions` / `capability_grants` | 能力目录与授予 | slug 命名空间格式；grant `UNIQUE(account_id, capability_slug)`（整套替换幂等）；`capability_slug` 反查；按账号继承查询走唯一索引前缀 |
| `domains` | 租户域名 | active 部分唯一 `(fqdn)` / `(account_id, service_slug)`；`(account_id, created_at desc)` 列表；`(fqdn, cooldown_until desc) WHERE released` 冷却核查；`status/released_at` 一致性 CHECK |
| `tunnels` | 内网穿透通道 | `token_hash` 唯一 + sha256 CHECK；active 部分唯一 `(subdomain)` / `(account_id, name)`；`(account_id, status, created_at desc)` 控制台；`expires_at` 到期清扫；`status/revoked_at` 一致性 CHECK |
| `turn_leases` | TURN 配额租约 | `UNIQUE(account_id, kind, quota_window)`（日桶 upsert / 并发租约）；`expires_at` 清扫 |
| `audit_events` | append-only 审计 | `(account_id, created_at desc, id desc)` 个人流；`(event_type, created_at desc, id desc)` 类型筛选；`(created_at desc, id desc)` 全站游标 |
| `settings` | 运行时配置 | `auth.registration_mode`（`open|invite|closed`）与 `auth.initial_password_ttl_hours`（默认 72）种子行 |

安全不变量（库层兜底）：所有凭据列只存 sha256 hex（CHECK 拒绝明文）；审计 `account_id`
`ON DELETE SET NULL` 保留历史；`meta` 为脱敏后 jsonb；`updated_at` 由应用写入（无隐藏触发器）。

## 10. 迁移与 bootstrap 语义

- **迁移**：goose 嵌入运行（`//go:embed`），版本表 **`hive_schema_migrations`**（与 Node 的
  `schema_migrations` / `*_schema_migrations` 互不干扰），PostgreSQL advisory lock `0x68697665`
  串行化并发 runner，单文件单事务，重跑零变更。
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

D1 部分的偏差（settings 表、补列、uuid 主键、invites 状态派生、能力外键、huma schema-link 关闭、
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
