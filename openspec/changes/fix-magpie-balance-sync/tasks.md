# Tasks: fix-magpie-balance-sync

## S. 规格

- [x] S1 `magpie-service` delta：ADD「Magpie Key 可看额度（quotas）」与「余额/用量本地缓存与定时同步（含触发式写路径刷新）」；MODIFIED「用户专属 Key 绑定与余额分发」补 quotas/缓存/「limit-key 为绝对值设置、Hive 持锁算增量（无 Magpie 计算型操作；reset-limit-key 仅重置已用计数不可当充值）」语义
- [x] S2 `chat-app` delta：首次绑定/改绑 MUST 开启 `quotas-key`（沿用现有失败清理/回滚）
- [x] S3 `openspec validate fix-magpie-balance-sync --strict --json` 有效且无新增 >500 字 WARNING

## M. 迁移、配置与客户端

- [x] M1 迁移 `server/db/migrations/0050_magpie_usage_sync.sql`：`magpie_user_keys` 增 `quotas_enabled`、`used_cents`、`remaining_cents`、`usage_synced_at`（CHECK 非负）与 Down
- [x] M2 Magpie 管理客户端：`AdminKey` 增 `Quotas`、`Spend`（today/month/total 的 calls/tokens/cost）解码；新增 `SetQuotas(ctx, keyID, enabled)` 调用 `POST /api/caller-keys/quotas-key`（单测覆盖）
- [x] M3 配置 `MAGPIE_SYNC_INTERVAL_SECONDS`（默认 300，范围 30–86400）+ config 测试；`deploy/hive/env.example` 文档
- [x] M4 sqlc 新查询（按 service 列绑定、更新用量缓存、插入/改绑带 quotas_enabled/used/remaining），`~/go/bin/sqlc`（或 v1.31.1）重新生成并同步 openapi（`spec emit`/`spec check`）

## H. 服务端同步与绑定

- [x] H1 `chatEnsureUserKey` 与 `chatRebindUserKey` 在设置上限/on-off 后调用 `SetQuotas(ctx, created.ID, true)`；失败走孤儿清理/回滚；绑定写入 `quotas_enabled=true`、`used_cents=0`、`remaining_cents=balance`（0 上限为 0）
- [x] H1b 触发式刷新：Magpie 写动作（`SetTotalCostLimit`/`SetKeyOff`/`SetConcurrency`/`SetQuotas`）返回或附带更新后的 `AdminKey`；`updateMagpieBinding`、`grantMagpieBalances`、trade 结算（`tradeGatewaySync`）在锁内把 `used_cents`/`remaining_cents`/`usage_synced_at` 与新上限一并落库（响应缺 `used` 时用 `spend.total.cost` 兜底 used、按 `newCap - used_cents` 推算 remaining，不谎报同步时间）；首绑/改绑为新 Key 只写初始列（`used_cents=0`、`remaining_cents=balanceCents`、`usage_synced_at=NULL`）；统一 helper 供未来充值路径复用；回滚语义不变。单测覆盖「分发/绑定更新后缓存立即变新、无需轮询」
- [x] H2 同步逻辑 `SyncMagpieUsage(ctx)`（兜底轮询）：逐启用服务解密 Web Key → `CallerKeys` → 按 `magpie_key_id` 匹配绑定 → 更新 `used_cents`（`used.cost`，缺失用 `spend.total.cost`）、`remaining_cents`（`used.costLeft`，缺失保持 NULL）、`usage_synced_at=now()`；`quotas=false` 时补调 `SetQuotas(true)`（成功才置 `quotas_enabled=true`）；单服务/单 Key 失败只 Warn，不中断其它
- [x] H3 serve 启动立即同步一轮 + 按 `MAGPIE_SYNC_INTERVAL_SECONDS` ticker（`server/cmd/hive/main.go` 与 `server/internal/httpapi/magpie_sync.go`）；进程退出 ctx 取消
- [x] H4 管理面 DTO（绑定列表/账号选项/绑定更新响应）透出 `quotasEnabled`/`usedCents`/`remainingCents`/`usageSyncedAt`；`balanceCents` 文档明确为「上限」而非余额
- [x] H5 测试：fake Magpie 验证创建/改绑调用 quotas-key 且失败清理；同步更新缓存（used/costLeft 换算分、负/缺失兜底）；quotas=false 自愈；单服务失败不影响其它；config interval；迁移 Up/Down。`TEST_DATABASE_URL=… go test -p 2 ./internal/magpie ./internal/config ./internal/httpapi ./internal/db -count=1`

## W. 前端文案与余额展示

- [x] W1 `/apps/magpie` 管理页可见「积分」文案全部改回「余额/额度」（默认余额额度、余额上限、批量分发余额、分发余额、累加余额上限、当前余额上限等），导航关键词与 `chat-app` 提示「积分管理」→「余额管理」；`/apps/points` 及 trade 积分文案不动
- [x] W2 绑定表新增「已用」「余额」（来自 `usedCents`/`remainingCents`，未同步显示 `—`）并保留「余额上限」（`balanceCents`）；`apps/web/src/lib/api.ts` 类型补可选缓存字段
- [x] W3 测试更新：`magpie-manage-page.test.tsx`、`nav-items.test.ts`（及其他引用处），`pnpm --filter @fde2e-hive/web test`、typecheck、build 通过

## V. 复核与收尾

- [ ] V1 独立子代理复核，P0/P1 清零
- [ ] V2 归档 + PR 合并 main + fde2e 指针；部署后验证既有 Key `quotas` 已开启、缓存同步生效
