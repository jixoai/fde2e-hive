# chat-points-wallet-balance — Tasks

- [x] 1.1 迁移 0064：`balance_cents := COALESCE(remaining_cents, GREATEST(balance_cents - used_cents, 0))`，`DROP COLUMN remaining_cents`；迁移测试（旧值 1000/33/967 → 967；无 remaining 兜底 cap−used；0 边）→ `server/internal/db/migration_points_wallet_balance_test.go`（含 Down 回滚/重建）
- [x] 1.2 查询与 sqlcgen：删 `remaining_cents` 读写（Insert/List/Update 查询与 `UpdateMagpieUserUsage*`），sqlc 重新生成；`UpdateMagpieUserUsage` 增加 `balance_cents` 参数（sync/refresh 写 costLeft，写路径传 NULL）
- [x] 1.3 服务端 DTO：`pointsBalanceDTO`/`chatKey*DTO`/confirm points 返回 `balanceCents`（可花费余额）+`usedCents`+`usageSyncedAt`，删除 `remainingCents`；默认/未绑定 0；JSON 不含剩余字段
- [x] 1.4 服务端写路径：充值 `balance += credits`；转账 `balance -= amount` / `+= amount`（校验余额）；grant add/set 与 update binding 改余额；账本/订单/审计 `balanceAfterCents` 记余额；写路径先读网关最新 `costLeft` 作为操作前余额，Magpie limit 内部派生 `balance+used`（0→最小正数+off，>0→on）
- [x] 1.5 定时同步与 refresh 写 `used_cents`（cost）与 `balance_cents`（costLeft）；refresh 在调 Magpie 前取 DB clock 快照并受 `updated_at < snapshot_at` 与 `usage_synced_at < snapshot_at` 双守卫（并用该快照写 `usage_synced_at`）；refresh 返回 DTO 同 1.3；管理端 `/api/apps/points` 与 `/api/apps/magpie` DTO 文案/字段改余额（`defaultBalanceCents` 语义「新绑定初始余额」，绑定列表仅余额/已用/并发）
- [x] 1.6 Hive web `/apps/magpie`、`/apps/points`、`lib/api.ts`、CLI `hive magpie` help/plan、OpenAPI 重生成、`docs/contract.md`（`openspec/specs` 按指示不动，归档阶段再投影）；全部「余额上限 / 积分上限 / Magpie cost 上限 / total cost 上限」文案清除（仅内部代码注释/并发上限保留）
- [x] 1.7 测试：更新/新增 Go 测试（DTO 无 remaining、充值/转账/管理分发余额语义、limit=余额+已用、迁移、sync/refresh 写 used+costLeft、无「cap」对外文案断言）；web vitest/typecheck；`go vet`、`go test ./...`、`spec emit` + `lint-cli`
- [x] 1.8 独立复核 + PR（Hive）→ PR #75 第 4 轮 delta 复核 VERDICT: MERGE（含 758bccf2 / 9a3c9cbb 两次 delta 确认），rebase 合并 `95cb9c45`（CI 8/8 绿）

## 验证

- PR #75 复核修复：P1-1 去掉对外 cap 语义（`E_POINTS_BALANCE_TOO_LARGE` / `balance_too_large` / 「最大记账值」文案，guard 扩到 contract.md + Go 对外字符串字面）；P1-2 refresh OpenAPI Description 改为 cost（已用）+costLeft（余额）写 used/balance；P1-3 仅改分组保留现有余额（defaultBalanceCents 仅首次绑定）；P2 去除「额度」措辞、probe fallback/costLeft=0 off 语义写入 contract 与注释、新增 stale-refresh 不抬高余额测试
- `cd server && go build ./... && go vet ./...` → pass（0 错误）
- `cd server && go test ./internal/db -count=1` → ok 4.3s；`go test ./internal/httpapi -count=1` → ok 100.4s（EXIT=0）
- 全量 `go test ./... -count=1`（上一提交轮次）→ 38 个包 ok / 0 FAIL
- `cd server && go run ./cmd/hive spec emit` → `spec emitted: api/openapi.json (1788827 bytes)`；`cd cli && go run . gen` → `operations_generated.go (63308 bytes)`
- `cd server && go run ./cmd/hive spec check` → `spec check: OK (api/openapi.json)`
- `cd server && go run ./cmd/hive spec lint-cli` → exit 0
- `cd cli && go test ./internal/cmd -run 'TestGeneratedTableFresh|TestOpenAPICoverage' -count=1` → ok
- `cd cli && go test ./... -count=1` → 全部 ok
- `pnpm typecheck` → 3 个 workspace 全部 Done
- `pnpm --filter @fde2e-hive/web test`（`pnpm test:web`）→ 125 test files / 1431 tests passed
- `pnpm lint` → 7 errors / 22 warnings；在 `git worktree` 的 HEAD 基线（未含本 change）复跑得到同样的 7 errors / 22 warnings，可确认全部为既有问题（`token-api-apply-dialog.tsx` 的 disable 注释、`chat-app.tsx` 的 Input 几何覆盖、`magpie-manage-page.tsx` 既有 `text-[11px]` 行），非本 change 引入
- 新增/改写用例：`TestPointsWalletBalanceMigration064`、`TestStaleFreshSyncCannotOverwriteNewerCache`、`TestChatPointsWalletDTOsAndTransfer`、`TestChatPointsRefreshUpdatesBalanceFromCostLeft`、`TestChatRechargeWalletCreditViaWebhook`、`TestMagpieAdminGrantAndBindingWalletBalance`、`TestNoCapWordingOnPointsSurfaces`、`TestNoCapWordingInOpenAPI` 全部通过
