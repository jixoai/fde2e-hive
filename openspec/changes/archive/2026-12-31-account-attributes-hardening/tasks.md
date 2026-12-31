# account-attributes-hardening — Tasks

- [x] 1.1 单源 `isAccountAttributesPath`（`account_attributes.go`），三处共用（middleware/origin/chat_auth）；删 `chatBearerAttributesPath`
- [x] 1.2 入口拒绝编码斜杠/点段（`%2f`/`%5c`/`..`/`%2e%2e`）→ 400 `E_VALIDATION`；测试 `/api/me/attributes/..%2forgs` 400、正常路径不变
- [x] 1.3 `hash` canonical 校验（re-encode 相等；否则 400 不落库）+ 测试（`AAAA…AAB` 被拒）
- [x] 1.4 `me-attribute-put` `MaxBodyBytes: 8192` + 测试（8KB 内合法 200、超限 413）
- [x] 1.5 删 `tradePasswordVerifier` 死类型
- [x] 1.6 `server/docs/contract.md`：CORS 头对齐 `setChatCORS`；补无效 cookie 回退语义段落
- [x] 1.7 门禁：`go build ./... && go vet ./...`；`go test ./internal/httpapi -run TestAccountAttributes -count=1`（临时库）；
      `spec check` / `lint-cli` / `gen --check`；`openspec validate account-attributes-hardening --strict --json`
- [x] 1.8 独立子代理复核（禁 Codex）→ `VERDICT: MERGE`（0 P0/P1；残余 3 项非阻断 P2：多层 %25 解码轮次上限、少量边角用例、413 复用 E_VALIDATION；verdict `/private/tmp/hive-review-account-attributes-hardening-verdict.md`；rebase fc528445 后 build/vet/target+short 测试/spec check/lint-cli/gen 全绿）

## 已实跑门禁

全部跑于 worktree `feat/account-attributes-hardening`（base `81ec2bdc`）；临时库
`hive_attr_hardening_1798719224_39398`（跑完已 DROP，未碰 `hive_go_dev`）。

- `cd server && go build ./... && go vet ./...` → exit 0（无输出）。
- `cd server && TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/<tmp>?sslmode=disable go test ./internal/httpapi -run 'TestAccountAttributes' -count=1`
  → exit 0，`ok github.com/jixoai/fde2e-hive/server/internal/httpapi 1.301s`（含新增
  `TestAccountAttributesEncodedPathRejectedAtEntry`、`TestAccountAttributesPutBodyLimit`）
  - 同包 `-short` 全量：`ok ... 58.968s`，exit 0
  - `go test ./internal/httpapi -run 'TestIsUnsafeAPIPath' -count=1` → exit 0
  - `go test ./internal/db -run TestMigration0058 -count=1`（同临时库）→ exit 0
- `cd server && go run ./cmd/hive spec emit` → 仅 `me-attribute-put` 新增 413 响应（OpenAPI +10 行）
- `cd server && go run ./cmd/hive spec check` → exit 0，`spec check: OK (api/openapi.json)`
- `cd server && go run ./cmd/hive spec lint-cli` → exit 0，`cli parity: OK (388 operations, 85 browser-only exceptions)`
- `cd cli && go run . gen --check` → exit 0，`gen check: OK (.../cli/internal/cmd/operations_generated.go)`
- `openspec validate account-attributes-hardening --type change --strict --json` → exit 0，`"valid": true, "issues": [], "failed": 0`
- `psql ... DROP DATABASE "hive_attr_hardening_1798719224_39398"` → `DROP DATABASE`，复查 datname 无残留
