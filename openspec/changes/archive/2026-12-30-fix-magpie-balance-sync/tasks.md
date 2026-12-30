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

- [x] V1 独立子代理复核，P0/P1 清零
- [x] V2 归档 + PR 合并 main + fde2e 指针；部署后验证既有 Key `quotas` 已开启、缓存同步生效

## 归档记录（2026-12-30）

- 最终 HEAD `cfa355d`（rebase 到 main `b1fdc53` 后：`1ce497a` impl + `5b07ca0` 复核修复 + 提案口径对齐）+ 归档提交；基线 `b1fdc53`。
- 复核：round1 独立对抗复核（`agent_44e6e62e`，HEAD `969fb0f`，基线 `0f52637`）**NO-MERGE**（P0=0，P1×2，P2×8）：
  - P1-1 兜底同步用写前 `CallerKeys` 快照覆盖触发式刷新的结果并伪造新 `usage_synced_at`；
  - P1-2 trade 结算在缓存落库失败时 `gateway.applied` 未记录 → 当前账号网关 cap/off 不回滚，且映射成 502。
  - 修复 `3306f71`（rebase 后 `5b07ca0`）：DB 时钟 `GetMagpieClockTime` 在 `CallerKeys` 前取 `snapshot_at`，usage/quotas 更新 SQL 加 `updated_at < snapshot_at` 守卫，写路径 cap 更新改 `clock_timestamp()` 且在自己 cap 更新后取快照，被守卫跳过的行不计 synced/healed；trade 结算先 append `gateway.applied` 再落缓存、错误按上游/DB 分开映射（502 vs 500）；P2 全修（未同步显示 `—` 门控、compose 透传 `MAGPIE_SYNC_INTERVAL_SECONDS`、spec 越界拒绝/首绑改绑初始列/spend 兜底、死代码清理与导出 `MagpieSyncInterval`/`MagpieSyncRunTimeout`、补改绑失败清理与单 Key 自愈失败隔离测试、文案与注释）；`cfa355d` 对齐 proposal 散文口径。
- delta 复核（`5b07ca0` + `cfa355d` 文档，全新库 `hive_magpie_sync_delta_review` 用后删除）**VERDICT: MERGE**：P1×2、P2×8 全 Fixed（非空断言验证）；rebase 到 `b1fdc53` 的冲突解决（`newHandler` 返回 `(http.Handler, *payEventHub, *api)`，`Server` 同时保留 `payEvents`/`api`，`pay_events_shutdown_test.go` 调用点更新）无回归，仅本 change 的 33 个文件相对 main 有差异；迁移编号 0050 紧随 main 的 0049（0047–0049 已由 pay/domain-scope 占用）。仅余 P3 注记（`trade_intents.go` 解密失败由 502 改为 500 属合理行为变化；`used_cents` DTO 仍非 null 由 UI `usageSyncedAt` 门控；`trade_gateway_sync_test.go` 清理共享表在串行下安全）。
- 归档校验：`openspec archive fix-magpie-balance-sync -y` → added 2 + modified 2（`magpie-service`、`chat-app`）；`openspec validate --specs` 50/50 passed、22 warnings（基线持平）；`magpie-service` / `chat-app` strict 0 issues。
- 门禁（`5b07ca0`，隔离库 `hive_magpie_sync_rebased`）：server `internal/magpie ./internal/config ./internal/db ./internal/httpapi` 全 ok；`spec check` OK；`spec lint-cli` OK；cli tests + `gen --check` OK；`openspec validate fix-magpie-balance-sync --strict` valid；web 94 files / 956 tests、typecheck、build 全绿；`gofmt -l` / `git diff --check` 干净。
- 未验证：真实 Magpie 与生产 11 个存量 Key 的 `quotas` 自愈 / 缓存同步（部署后验证）；未做浏览器 E2E 视觉检查。

