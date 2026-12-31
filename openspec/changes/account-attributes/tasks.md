# account-attributes — Tasks

- [x] 1.1 `server/db/migrations/0058_account_attributes.sql`：建 `account_attributes` 表（PK (account_id, key)、账号级联、key CHECK `^[a-z][a-z0-9_.-]{0,63}$`、value 大小 CHECK ≤4096 字节）；Down DROP TABLE
- [x] 1.2 `server/internal/db/migration_account_attributes_test.go`：`TestMigration0058AccountAttributes`（Up 表/约束/PK 冲突/非法 key/超长 key/4096·4097 边界/级联删除；Down 删表 + 重新 Up）
- [x] 2.1 `server/internal/db/queries/account_attributes.sql` + `sqlc generate` → `sqlcgen/account_attributes.sql.go`（List/Get/Upsert/Delete）
- [x] 2.2 `server/internal/httpapi/account_attributes.go`：4 个 huma 端点（me-attributes-list / me-attribute-get / me-attribute-put / me-attribute-delete）；key allowlist（仅 trade_password）；trade_password verifier shape 校验（v/alg/iterations 范围/整数、salt 绑定 accountId、hash 43 字符 base64url 32 字节、未知字段拒绝、≤4096 字节、location 定位）；upsert/delete 与审计同事务
- [x] 2.3 鉴权：`sessionMiddleware` 仅 `/api/me/attributes` 前缀支持 chat Bearer（`AuthSourceChat`，`chatSessionSnapshot` 复用）；`enforceSessionAudience` 对该前缀放行 chat snapshot，其它 `/api/me/*` 仍拒绝；`requireAttributeOwner` 拒绝 PAT/CLI 机器凭据（403）并对其余 chat snapshot 走 `chatRequireSession`（banned/mustChange/外部应用门）
- [x] 2.4 CORS/origin：`chatPathAllowsChatOrigins` 与 `chatCORSMiddleware` 覆盖 `/api/me/attributes`（含 OPTIONS 204、Allow-Methods 含 GET/PUT/DELETE、Allow-Headers 含 Authorization/Content-Type）
- [x] 2.5 审计 `account_attribute.set`/`account_attribute.delete`（`audit.Summary` 中文）、`humanize.eventTypeLabels` 中文标签、`auditMetaReadAllowlist` 补 `attributeKey`/`valueBytes`/`deleted`
- [x] 2.6 CLI 元数据：`cli_operations.go` 4 个 OperationID 归 browser-only（`reasonAccountAttributes`，与源码 `// hive-cli:ignore:` 对齐）
- [x] 3.1 集成测试 `server/internal/httpapi/account_attributes_test.go`：cookie CRUD/隔离/幂等删除/审计 meta；chat Bearer 读写 + 未知/过期 401 + 其它 `/api/me/*` 拒绝；banned/mustChange；hive cookie 403；PAT（Bearer + x-api-key）4 操作 403 且 chat Bearer 仍可用；key allowlist；verifier 各类非法 shape 且不落库；iterations 边界 100000/2000000 成功；CORS 预检/恶意 origin 403
- [x] 3.2 回归：指定 httpapi 测试集、`go test ./internal/db`、`./internal/humanize`、`./internal/config`、`TestBrowserOperationsDeclareReason|TestValidateCLIReason|TestCLI`
- [x] 4.1 文档 `server/docs/contract.md` §5.2 账号属性（鉴权/allowlist/shape/错误码/CORS/审计/CLI）
- [x] 4.2 OpenSpec：proposal/tasks/specs delta（`accounts` 新增「账号属性」Requirement）+ `openspec validate account-attributes --strict --json`
- [x] 5.1 `go run ./cmd/hive spec emit` + `spec check` + `spec lint-cli` + `cd cli && go run . gen` + `gen --check`
- [x] 5.2 `go build ./... && go vet ./...`

## 已实跑门禁（证据）

- `cd server && go build ./... && go vet ./...` → OK
- `TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_attr_dev?sslmode=disable go test ./internal/httpapi -run 'TestAccountAttributes' -count=1` → PASS（7 用例）
- `... go test ./internal/httpapi -run 'TestZeroStorage|TestPoints|TestChatWS|TestHostGateway|TestChannel|TestOldChatRoutes|TestComm|TestChatConfig|TestHostResponse|TestAccountAttribute|TestMe' -count=1` → 见交付报告
- `... go test ./internal/db -count=1` / `./internal/humanize` / `./internal/config` → PASS
- `cd server && go run ./cmd/hive spec check` → OK；`go run ./cmd/hive spec lint-cli` → OK
- `cd cli && go run . gen --check` → OK；`go test ./internal/cmd -run 'TestGeneratedTableFresh|TestOpenAPICoverage'` → PASS
- `openspec validate account-attributes --strict --json` → valid（0 issue）
