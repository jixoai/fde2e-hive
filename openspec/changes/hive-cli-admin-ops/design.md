# Design: hive-cli-admin-ops

## 1. 问题与证据（2026-11-14 本地全链 E2E 实测）

E2E 环境：一次性 PG `hive_cli_e2e`（docker `hive-dev-db` 127.0.0.1:15432）+ `hive serve`
（127.0.0.1:13850, HIVE_ENV=development）+ 临时 HOME + `HIVE_CREDENTIAL_STORE=file`；
PKCE 浏览器腿用 curl 真机模拟（`POST /api/auth/login` 拿会话 → 确认授权 URL 参数 →
`POST /api/cli/token` 批准腿 → GET 回环回调）。

实测失败三条（均为「命令存在但走不通」）：

| # | 现象 | 证据 |
|---|---|---|
| 1 | `hive endpoints set-turn --kbps 3000 --yes` → `unknown flag: --kbps` | 文档（README 迁移表、`coverage_test.go` 覆盖注释）都写 `hive endpoints set-turn`；实现却把 set-turn 注册在 `endpoints bandwidth` 之下（`endpoints.go` `newEndpointsBandwidthCommand`） |
| 2 | `hive invites list` / `settings get` → 403 `E_FORBIDDEN 管理员操作不支持 API 令牌` | 服务端 `requireAdminConsole`（`security.go:128`）拒绝一切机器凭据（保留 Node adminGuard 语义）；CLI 唯一凭据=PKCE 换票 PAT → **管理员用 CLI 也永远不可用**。CLI 的 403 hint 还引导「用管理员账号 `hive auth login`」——该路径无效（误导） |
| 3 | `hive tokens list` stderr 出现 `page=0 pageSize=0` | `GET /api/tokens` 契约仅 `items,total`；`resources.go decodeItems` 对所有列表统一打印零值假字段 |

另有两处为**测试数据/环境**问题（非产品缺陷，修正脚本即可）：
- 用户名含 `-`（`e2e-alpha`）→ 服务端规则 `^[a-z0-9]{3,30}$`（改 `e2ealpha`/`e2esub1`）；
- proxy 目标 `http://127.0.0.1:13850` 被拒（回环地址安全校验，属设计）→ 改公网 URL（如 `https://example.com`）；
- 本地 serve 未配 `TURN_SECRET` → `webrtc ice` 返回 E_UNAVAILABLE（属预期降级；本地 E2E 需在 serve.env 补 `TURN_SECRET`）。

## 2. 服务端修复设计（A 组）

### 2.1 `api_tokens.issued_via`

- 迁移 0014（已草稿，见 `db/migrations/0014_api_tokens_issued_via.sql`）：
  `issued_via text NOT NULL DEFAULT 'self_service' CHECK (issued_via IN ('self_service','cli'))`。
- `self_service`：`POST /api/tokens` 等自服务通道；`cli`：`POST /api/cli/token` 换票腿。
- 列**不进入任何响应体**（DTO 零变更，OpenAPI 零漂移）。

### 2.2 调用点改动

1. `internal/db/queries/tokens_api.sql`：`CreateAPIToken` 加 `issued_via` 参数；
   重新 `~/go/bin/sqlc generate`（生成物零手改）。调用点两处显式传值：
   - `internal/httpapi/security_cli.go`（换票腿）→ `"cli"`
   - `internal/httpapi/security.go`（`createToken`）→ `"self_service"`
   - `internal/db/queries_ledger_test.go`（4 处测试 helper）→ 补参
2. `internal/httpapi/pat.go`（Bearer 解析，inline SQL）：SELECT 增 `t.issued_via`，
   写入 Snapshot 新字段；`internal/session/session.go` 加常量
   `IssuedViaSelfService/IssuedViaCLI` 与 `Snapshot.TokenIssuedVia`。
3. `internal/httpapi/security.go requireAdminConsole`：
   机器凭据放行当且仅当 `TokenIssuedVia == "cli"`（角色仍由 `requireAdmin` 前置把关，
   非 admin 照旧 403）。同步更新注释（语义：self_service PAT 维持拒绝）。

### 2.3 测试（security_test.go 模式：`requireSecurityDatabase` + `newTestEnv` + 直插 `api_tokens` 行）

- self_service PAT（admin 账户）→ invites/settings 403「不支持 API 令牌」；
- CLI 令牌（admin）→ invites list / settings get / set 200；
- CLI 令牌（非 admin）→ 403（角色不足）；
- 既有用例（`TestSecurityAuthSettings`、invites、cli token 系列）回归。

## 3. CLI 修复设计（B 组）

- `endpoints.go`：把 set-turn 从 `newEndpointsBandwidthCommand` 抽出，注册到 endpoints 命令层
  （`hive endpoints set-turn`），更新 README/覆盖矩阵注释（两处本就按扁平写，实现改齐文档）。
- `resources.go decodeItems`：先 `json.Unmarshal` 到 `map[string]any` 探测实际键，
  只对**存在的**键上屏（tokens 列表 → 仅 `total=…`）。
- 追加单测：set-turn 路径可执行（等价的命令结构断言）、decodeItems 键集合行为。

## 4. 验证与部署

1. `cd server && gofmt -l . && go vet ./... && go test ./... -count=1`；`cli` 同。
2. 本地全链重跑：`cli/scripts/e2e/00-setup.sh`（重建干净 DB）→ `01-login.sh` → `10-chain.sh`
   → 期望 0 unexpected failures（skills/bugsink 因本地缺上游仍为「预期失败」软步骤）。
3. 生产部署：`deploy/hive/deploy-go.sh`（含迁移 0014），部署后只读链复核
   （health/whoami/overview/accounts list/invites list/settings get/skills catalog）。
4. HTML 报告（P7）随 `hive-cli-go` P7 一起出。

## 5. 交接备注（2026-11-14）

- 当前仓库状态：本 change 的 proposal/tasks/specs + 迁移 0014 草稿已入库（wip 提交）；
  **尚未做**：sqlc 重生成、pat.go/session/guard 改动、CLI B 组改动、全部测试与 E2E 复跑。
- E2E 脚本与复现说明：`cli/scripts/e2e/`（含浏览器腿模拟）；本地运行产物在 `/tmp/hive-cli-e2e`。
- 相关决策上下文：change `hive-cli-go`（P7/V2）、`openspec/specs/api-tokens`；
  安全立场讨论见本 change proposal「Impact」。
