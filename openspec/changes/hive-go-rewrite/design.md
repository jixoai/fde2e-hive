# Design: hive-go-rewrite

## 1. 目标架构

```
server/                              # Go module: github.com/jixoai/fde2e-hive/server
├─ cmd/hive/main.go                  # 单入口：serve | migrate | bootstrap-admin | spec | cli
├─ internal/
│  ├─ config/                        # env 解析（沿用现有变量名与语义）
│  ├─ db/                            # pgx pool + 迁移 runner（兼容 schema_migrations）
│  ├─ auth/                          # session / password(Argon2id PHC) / PAT / invite / cli-pkce
│  ├─ domain/                        # accounts / capabilities / domains / tunnels / tokens / audit
│  ├─ http/                          # 路由、中间件（鉴权/限流/审计 fail-closed/错误映射）
│  ├─ worker/site/                   # Host 路由 + 1s 缓存 + 反代
│  ├─ worker/tunnel/                 # frps server plugin（Login/NewProxy/NewWorkConn/CloseProxy）
│  ├─ worker/webrtc/                 # TURN REST 凭证 + 配额 + ICE
│  └─ spec/                          # 操作目录（单源）→ OpenAPI 生成 + 校验
└─ go.mod
```

- **一个镜像、四个进程**：`hive serve api|site|tunnel|webrtc`；每个进程只加载自己的秘密
  （api: DATABASE_URL/AUTH_SECRET；site: SITE_*；tunnel: FRPS_PLUGIN_SECRET/TUNNEL_*；
  webrtc: TURN_SECRET）——**不合并为单进程**（保留 blast radius 与网络暴露面）。
- 前端 `apps/web` 不变；静态产物仍由 OpenResty 或 site-worker 提供。

## 2. 依赖选型

| 用途 | 选型 | 理由 |
|---|---|---|
| HTTP 路由 | `net/http`（Go 1.22 pattern mux）或 `chi` | 标准库足够；chi 仅在需要中间件链时引入 |
| PG | `jackc/pgx/v5` + `pgxpool` | 事实标准，事务/COPY/类型支持完整 |
| 密码 | `golang.org/x/crypto/argon2` | 直接校验现有 PHC 哈希 |
| 契约 | `getkin/kin-openapi` | 请求/响应校验 + 生成物比对 |
| frps plugin | `github.com/fatedier/frp/pkg/plugin/server`（仅类型） | 与 frps v0.62.1 协议同源 |
| 日志 | `log/slog`（JSON） | 结构化、零依赖 |
| 配置 | 环境变量（沿用现有名） | 与 compose/.env 完全兼容 |
| 测试 | 标准 `testing` + `httptest` + 真实 PG（TEST_DATABASE_URL） | 与现有测试库隔离策略一致 |

构建：`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w"`；
镜像 `gcr.io/distroless/static-debian12` 或 `scratch`（含 CA 证书）。

## 3. 契约门（换实现不换行为）

- 操作目录单源迁到 `server/internal/spec/operations.go`（44 操作 + audience/scopes 元数据）。
- `hive spec emit` 生成 `openapi/hive.openapi.json`（committed）；`hive spec check` 比对字节。
- CI：`hive spec check` + CLI `generate --check` + 针对 Go 二进制的契约测试
  （每个操作：方法/路径/参数/状态码/错误码枚举）。
- 过渡期 Node 门保留：两套生成物必须字节一致；B6 后移除 Node 门。
- 不变量：两套服务签名（`x-hive-ts/x-hive-sign` 与 `x-fde2e-*`）、错误码枚举、限流/审计
  fail-closed、`/v1/introspect` 的「凭据进 body + 原始路径验签」。

## 4. Strangler 阶段

| 阶段 | 范围 | 验收 |
|---|---|---|
| B0 | Go 骨架 + 配置/DB/迁移 + spec 工具 + CI | `hive spec emit` 与现有 JSON 字节一致；迁移 0001–0006 幂等；`go test ./...` 绿 |
| B1 | webrtc-worker | 契约测试全绿；coturn 真实 Allocate（临时凭证可用）；与 Node 对拍 24h 无差异 |
| B2 | site-worker | Host 路由/缓存/反代一致；`app-hivsmoke1109.site.fde2e.com` 验收；p99 不劣于 Node |
| B3 | tunnel-worker | frpc 真连全链路（Login/NewProxy/NewWorkConn/CloseProxy）；每通道令牌校验；吊销即时生效 |
| B4 | api（含 auth） | 44 操作契约测试；登录/注册三模式/改密/邀请/令牌/CLI 授权 E2E；审计 fail-closed；限流；双跑对拍 |
| B5 | CLI（建议） | 命令树与现版一致；PKCE 登录 + 令牌 + 产品命令 E2E |
| B6 | 下线 Node + 镜像瘦身 + 文档 | 生产只跑 Go 镜像；内存/镜像/冷启动基线复测；回滚演练通过 |

每阶段独立可上线、独立可回滚；上一版 Node 镜像保留 ≥2 周。

## 5. Auth 迁移（最高风险）

**现状事实**：better-auth 1.7.18 仅用 6 个 API 入口 + username/admin/apiKey 插件 + 邀请核销
事务钩子；前端不直连 better-auth SDK；密码为 Argon2id PHC（m=19456,t=2,p=1,len=32）；
会话为 `session` 表不透明 token + 签名 cookie；PAT 为 `apikey` 表哈希存储。

**Go 方案**：

1. **密码**：解析 PHC 字符串 → `argon2.IDKey` 校验；新哈希用同参数。**存量用户无感**。
2. **会话**：`session` 表结构不变；新 cookie 名 `hive_session`（HttpOnly/Secure/SameSite=Lax），
   token 为 32B CSPRNG 的 base64url；DB 存 token 原文（与现表语义一致）或哈希（更优，
   但需一次性迁移——默认存哈希 + 启动时兼容旧行）。**切换窗口一次性全员重登**。
3. **PAT**：先验证 better-auth 的 key 哈希算法；可复刻则存量令牌继续可用；不可复刻则
   标记旧 key 失效并通知重发（构建 `apikey` 兼容读取层，切换时统一处理）。
4. **邀请核销**：`SELECT … FOR UPDATE` + 同事务建号/预置 grants/核销记录；
   失败 ROLLBACK，并发由行锁 + 唯一索引兜底（与现实现同语义）。
5. **子账号/能力/mustChangePassword/CLI PKCE**：显式事务代码；能力集派生与 401 降级规则照抄规格。
6. **审计 fail-closed**：业务写入与审计写入同事务；审计失败 → 5xx 且业务回滚。
7. **兼容测试矩阵**：Node 写 → Go 读；Go 写 → Node 读（切换前）；覆盖登录/注册/改密/邀请/
   令牌/CLI 授权/封禁/能力变更。

## 6. 数据与迁移

- 迁移文件与 runner 语义不变（编号升序、单事务、`schema_migrations` 幂等）。
- Go 只执行既有迁移；新增迁移只增列/索引，不改既有语义。
- 双写禁用：同一时刻只有一个实现写库（切换窗口用维护页/只读模式，避免双写）。

## 7. 部署与回滚

```
本机:  GOOS=linux go build → docker build（distroless, 二进制 COPY）
      docker save | ssh fde2e-cloud 'docker load'
服务器: docker compose up -d（不 build；无 node/pnpm 依赖）
```

- 镜像 tag＝`<git-short>-<timestamp>`；compose 记录 `HIVE_IMAGE_TAG`。
- 回滚：`HIVE_IMAGE_TAG=<上一版> docker compose up -d`（<5 分钟）。
- 部署锁与内存预检由 `ops-deploy-hardening` 提供（先决）。

## 8. 性能与资源预算

| 指标 | 现状 | 目标 |
|---|---|---|
| hive 常驻内存 | ≈247MB | ≤90MB |
| 镜像大小 | ≈4×400MB | 1×≈20MB |
| 冷启动 | 秒级 | <100ms |
| 依赖运行时 | Node 24 | 无（静态二进制） |
| 生产机编译 | 是 | **否** |

## 9. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 行为回归 | 契约测试 + 双跑对拍 + 逐服务切换 + 回滚镜像 |
| auth 切换故障 | 一次性重登 + PAT 重发预案 + 兼容矩阵 + 维护窗口 |
| frps plugin 协议偏差 | 用官方 Go 协议类型 + e2e 真连（frpc 容器） |
| 代理缓存语义差异 | 指纹/ETag/1s 缓存行为对拍；不做「优化性改动」 |
| 双栈维护成本 | 过渡期 ≤1 个发布周期，B6 立即删 Node 实现 |
