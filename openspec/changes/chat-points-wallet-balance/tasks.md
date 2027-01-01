# chat-points-wallet-balance — Tasks

- [ ] 1.1 迁移 0061：`balance_cents := COALESCE(remaining_cents, GREATEST(balance_cents - used_cents, 0))`，`DROP COLUMN remaining_cents`；迁移测试（旧值 1000/33/967 → 967；无 remaining 兜底 cap−used；0 边）
- [ ] 1.2 查询与 sqlcgen：删 `remaining_cents` 读写（Insert/List/Update 查询与 `UpdateMagpieUserUsage*`），`go generate`/sqlc 重新生成
- [ ] 1.3 服务端 DTO：`pointsBalanceDTO`/`chatKey*DTO`/confirm points 返回 `balanceCents`（余额）+`usedCents`+`usageSyncedAt`，删除 `remainingCents`；默认/未绑定 0；JSON 不含剩余字段
- [ ] 1.4 服务端写路径：充值 `balance += credits`；转账 `balance -= amount` / `+= amount`（校验余额）；grant add/set 与 update binding 改余额；账本/订单/审计 `balanceAfterCents` 记余额；Magpie limit 内部派生 `balance+used`（0→最小正数+off，>0→on）
- [ ] 1.5 定时同步与 refresh 只写 `used_cents`/`usage_synced_at`；refresh 返回 DTO 同 1.3；管理端 `/api/apps/points` 与 `/api/apps/magpie` DTO 文案/字段改余额（`defaultBalanceCents` 语义「新绑定初始余额」，绑定列表仅余额/已用/并发）
- [ ] 1.6 Hive web `/apps/magpie`、`/apps/points`、`lib/api.ts`、CLI `hive magpie` help/plan、OpenAPI 重生成、`docs/contract.md`、openspec specs 同步；全部「余额上限 / 积分上限 / Magpie cost 上限 / total cost 上限」文案清除（仅内部代码注释/并发上限保留）
- [ ] 1.7 测试：更新/新增 Go 测试（DTO 无 remaining、充值/转账/管理分发余额语义、limit=余额+已用、迁移、refresh/同步只写 used、无「cap」对外文案断言）；web vitest/typecheck/lint；`go vet`、相关 `go test`、`spec emit` + `lint-cli`
- [ ] 1.8 独立复核 + PR（Hive）
