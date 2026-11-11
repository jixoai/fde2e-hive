# 处理器并行切片地图（I 阶段）

> 目的：让 3 个处理器代理在同一 `server/internal/httpapi` 包内并行工作而**不互相踩文件**。
> 本文件是分派契约；冲突时以本文件为准。新增/调整切片先改本文件。

## 0. 已经冻结的共享面（处理器代理**禁止修改**）

| 文件 | 作用 | 所有权 |
|---|---|---|
| `server/internal/httpapi/server.go` | 路由装配（`NewHandler`） | **仅集成代理**（每波结束加 `registerX` 调用） |
| `server/internal/httpapi/middleware.go` | 会话解析/失败封闭策略/强改密门/请求元信息 | 冻结 |
| `server/internal/httpapi/shared.go` | 分页 `normalizePage`/`pageEnvelope`、`requireSession`/`requireAdmin`/`resolveScope` | 冻结（缺助手先提需求） |
| `server/internal/httpapi/account.go` | `AccountDTO`/`CapabilityDTO` 及人话映射 | 共享只读；需要加字段走集成代理 |
| `server/internal/httpapi/errors.go`、`dummy_hash.go` | 错误映射、登录等时哈希 | 冻结 |
| `server/internal/db/queries/**`、`sqlcgen/**`、`sqlc.yaml` | 查询层 | **仅查询层代理**（Q 波） |

**策略已自动推导**：`NewHandler` 从 huma 已注册路径生成受保护集合（`publicAPIPaths` 白名单除外），
新端点**默认要求会话**；未知 `/api/*` 仍 404。处理器代理无需登记任何路径表。

**机器凭据已就位**（`pat.go` + `sessionMiddleware`）：无可用会话时回落到
`Authorization: Bearer` / `x-api-key`（非 Bearer 的 Authorization **不回落**），
令牌按 `sha256` 十六进制查 `api_tokens`，吊销/过期与未知同为 401，封禁为 401 `E_ACCOUNT_BANNED`，
并尽力更新 `last_used_at`。处理器里可用：

- `snap.Machine()` / `snap.HasScope("domains:write")`
- `requireScope(ctx, "domains:write")`（浏览器会话直接通过）
- 令牌 scope 白名单沿用现有 9 项 `资源:动作`（`account:read`、`audit:read`、`domains:read|write`、
  `tunnels:read|write`、`turn:read`、`tokens:read|write`）——**不要**擅自换成 22 项能力目录；
  P2 若让 `/tokens` 复用能力选择器，需先定 scope↔capability 映射，属另行决策。

## 1. 切片与文件所有权

每个切片 = **一个主文件**（`internal/httpapi/<group>.go`）+ 一个测试文件（`<group>_test.go`）。
组内可拆多个文件，但必须用 `<group>_` 前缀，绝不碰别组前缀。

### A. 认证注册 · 账号与能力（`accounts.go` / `accounts_*.go`）
端点（**以 `apps/web/src/lib/api.ts` 的真实调用为准**，`openapi/hive.openapi.json` 为形状参考）：
- 公开（已在 `publicAPIPaths` 白名单，无需会话）：
  `GET /api/auth/registration-policy`、`GET /api/auth/username-available`、
  `POST /api/auth/register/open`、`POST /api/auth/register/invite`
- `GET /api/admin/accounts?page&pageSize&search`：admin only
- `POST /api/admin/accounts`：admin 建号
- `POST /api/admin/accounts/{id}/ban` / `unban`：admin；原因；审计
- `POST /api/admin/accounts/{id}/reset-initial-password`：admin；一次性临时密码
- `GET /api/admin/accounts/{id}/capabilities`：有效能力（source/过期）
- `PUT /api/admin/accounts/{id}/capabilities`：**批量替换**（`grants[]`）
- `POST /api/admin/accounts/{id}/capabilities`：单项授予
- `DELETE /api/admin/accounts/{id}/capabilities/{capability}`：回收
- `GET /api/accounts/sub?page&pageSize&search&parentAccountId`：主账号或 admin
- `POST /api/accounts/sub`：创建子账号（能力继承）
- `GET /api/capabilities/catalog`：**能力目录**（22 项 / 9 组 / risk，前端 PermissionPicker 的单源；
  契约见 `apps/web/src/lib/capability-catalog.ts` 的 `CapabilityCatalogItem`）

### B. 资源：域名 / 通道 / TURN（`resources.go` / `resources_*.go`）
- `GET /api/domains?page&pageSize&status&all&userId`
- `POST /api/domains`：申请（唯一冲突 → `E_CONFLICT`）
- `POST /api/domains/{id}/release`：释放（按 **id**，不是 fqdn）；审计
- `GET /api/domains/options`
- `GET /api/tunnels?page&pageSize&status&all&userId`
- `POST /api/tunnels`：创建（配额、子域唯一、到期）
- `DELETE /api/tunnels/{id}`：吊销（owner/admin）
- `GET /api/tunnels/options`
- `GET /api/tunnels/{id}`：详情（治理令牌/连接参数，敏感字段**只在 owner 视图出现**）
- `GET /api/webrtc/ice`：TURN 临时凭证 + ICE 列表
- `GET /api/webrtc/usage`：日额度/已用（只读，待接入）

### C. 安全与运维：令牌 / 邀请码 / 审计 / 设置 / 改密 / CLI 授权（`security.go` / `security_*.go`）
- `GET /api/tokens`：本人令牌（无 all 参数）
- `POST /api/tokens`：一次性明文 + scopes + expiresInDays
- `DELETE /api/tokens/{id}`：吊销
- `GET /api/admin/invites?page&pageSize`
- `POST /api/admin/invites`：创建（note/maxUses/expiresAt/grants）
- `POST /api/admin/invites/{id}/revoke`：吊销（**POST**，不是 DELETE）
- `GET /api/audit?page&pageSize&type&since&until&all`：admin 可 `all`，普通账号仅自身
- `GET /api/admin/settings/auth` / `PUT /api/admin/settings/auth`（**注意 `/auth` 后缀**）
- `POST /api/auth/password`：改密（校验旧密码；清 `mustChangePassword`；吊销其它会话）
- `POST /api/cli/token`：会话批准签发一次性 code / CLI 换票（PKCE S256）。
  该路径已列入 `optionalSessionPaths`（双模式：批准腿要会话、换票腿不需要），**两种腿由 handler 自行判定并拒绝缺失方**

## 2. 并发纪律

1. **只写自己前缀的文件**；需要共享结构（DTO 字段、错误码）→ 在最终报告里列出，由集成代理统一加。
2. **查询层缺口**：优先用 Q 波产出的 `a.queries.*`。若确实缺一条查询，**允许**在自己的文件里用
   `a.pool.Query/QueryRow` 写内联 SQL 救急，但必须：
   - 参数化（禁止字符串拼 SQL）；
   - 标 `// TODO(sqlc): <查询名>`；
   - 在最终报告的「查询缺口」节列出（集成代理串行折进 sqlc）。
   **禁止**改 `internal/db/**`、**禁止**运行 `sqlc generate`（会与其它切片竞写生成物）。
3. **审计 fail-closed**：写操作必须与被审计的业务变更**同一事务**（`db.WithTx` 或 `pool.Begin`）；
   审计失败 = 业务回滚。
4. **错误**：统一 `apierr.New(...)`；`databaseError(err)` 用于基础设施失败；不得把 SQL 错误透给客户端。
5. **人话字段**：沿用 `AccountDTO` 模式（原始枚举 + `*Label`），新 DTO 必须有 `technical` 子对象。
6. **权限**：一律 `requireAdmin` / `resolveScope`；禁止在 handler 里手写 `role == "admin"` 分支以外的判断。
7. **测试**：每个端点至少一个 httptest 契约测试（未登录 401 / 非 admin 403 / 正常 200）；
   写操作加领域测试（真 PG 用 `HIVE_TEST_DATABASE_URL`，无 env 时 `t.Skip`）。
8. **不 commit**；每波结束统一提交。

## 3. 门

```
cd server
gofmt -l .
go build ./...
CGO_ENABLED=0 go build ./...
go vet ./...
go test ./internal/httpapi/ -count=1
go run ./cmd/hive spec emit --out api/openapi.json   # 仅集成代理执行
go run ./cmd/hive spec check
```

> 并行期间 `go build ./...` 会包含别组未完成的文件。只对自己的包负责：
> `go test ./internal/httpapi/ -run 'TestAccounts'`（或对应组前缀）为绿即可；
> 全量绿由集成代理在每波末确认。

## 4. 集成代理每波收尾清单

1. `server.go` 加 `registerAccounts(a)` / `registerResources(a)` / `registerSecurity(a)`（按完成情况）。
2. 串行运行 `sqlc generate`，把各组的 `TODO(sqlc)` 内联查询折进查询层。
3. `spec emit` + `spec check`（漂移门）。
4. 全量 `go test ./... -count=1` + `CGO_ENABLED=0 go build`。
5. 提交（显式路径）；更新 `openspec/changes/hive-go-rewrite/tasks.md` 勾选。
