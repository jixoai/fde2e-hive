# Proposal: fix-magpie-balance-sync

## Why

Owner 2026-12-30 指出两处后台问题：

1. **后台对「余额」有误解**：`magpie_user_keys.balance_cents` 实际是 Hive 通过 Magpie `limit-key` 下发的 **total cost 额度上限**，不是余额；Hive 从未读取 Magpie 返回的 `used`（`cost`/`costLimit`/`costLeft`/`spent`）与 `spend`，也没有定时把真实用量/余额同步回本地缓存，余额只在写路径（绑定/分发）时变动，用户消费后不会更新。
2. **Hive 在 Magpie 上创建的专属 Key 未开启「可看额度」**（Magpie `quotas-key` → `Key.Quotas`）：`AddCallerKey` 只发 `{name}`，没有设置 `quotas`，因此这些受限 Key 调 `/v1/magpie/quotas`、`/v1/magpie/accounts` 等会被拒（`scopeQuotas`）；Owner 预期该开关应开启。
3. **文案错位**：commit `693a581` 把 `/apps/magpie` 管理页的「余额」文案统一改成了「积分」（与 `/apps/points` 积分交易概念混淆）；Magpie 的 cost 上限/余额不是积分，界面显示「积分上限」误导。

## What Changes

1. **Magpie Key 开启「可看额度」（quotas）**：
   - 新增 Magpie 管理客户端方法 `SetQuotas(ctx, keyID, enabled)` → `POST /api/caller-keys/quotas-key {key, quotas}`。
   - Hive 创建专属 Key（首次绑定 `/api/chat/key/ensure` 与改绑 rebind）在 `limit-key`/`off-key` 之后 MUST 调 `quotas-key` 开启 `quotas=true`；失败按现有孤儿 Key 清理/回滚路径处理。
   - 定时同步时如发现绑定的 Key 的 Magpie `quotas` 为 false，MUST 补设 `quotas-key=true`（存量 11 个 Key 自愈）；结果缓存到 `magpie_user_keys.quotas_enabled`。
2. **余额/用量本地缓存 + 定时同步（兜底轮询）**：
   - 迁移 `0050_magpie_usage_sync.sql`：`magpie_user_keys` 增 `quotas_enabled boolean NOT NULL DEFAULT false`、`used_cents integer NOT NULL DEFAULT 0 CHECK (used_cents >= 0)`、`remaining_cents integer CHECK (remaining_cents IS NULL OR remaining_cents >= 0)`、`usage_synced_at timestamptz`。金额均由 Magpie `used.cost`/`used.costLeft`（USD）按分四舍五入（`math.Round(v*100)`）换算；`used` 缺失时用于 `spend.total.cost` 兜底，`remaining_cents` 保持 NULL（未知/无限）。
   - `magpie.AdminKey` 增 `Quotas bool`（`quotas`）与 `Spend`（`spend.today/month/total`）解码；`CallerKeys` 保留完整字段。
   - 后台同步任务：`serve` 启动即跑一轮，之后按间隔（`MAGPIE_SYNC_INTERVAL_SECONDS`，默认 300，范围 30–86400）定时；逐启用服务解密 Web Key → `CallerKeys` → 按 `magpie_key_id` 匹配本地绑定 → 更新缓存列（并补 `quotas-key`）。单服务失败仅 Warn 日志、不影响其它服务与 API；不写每轮审计。
   - 管理面只读透出：`GET /api/apps/magpie/bindings`、`/api/apps/magpie/accounts`（以及绑定更新响应）返回 `quotasEnabled`、`usedCents`、`remainingCents`（nullable）、`usageSyncedAt`（nullable）；`balanceCents` 保留为「下发上限」语义并补充文档说明「即 Magpie total cost 上限，不等于余额」。
3. **触发式更新（写路径即时刷新缓存，轮询只是兜底）**：
   - Magpie Web API 的 `limit-key` 是**绝对设置**（提交完整 `limit.cost`），没有 `+$10` 这类计算型增量操作；`reset-limit-key` 只把窗口 `Since` 重置为 now（清空已用计数），**不能**拿来当充值。但 Magpie 对 `period=total` 的 limit 在 `limit-key` 改 cap 时保留原 `Since`（`sinceOf` 同窗口返回旧 `Since`），所以「已用」从同一时刻累计，`新 cap = 旧 cap ± amount` 在语义上就等于余额加减；Hive 必须在持锁内自行做这个加/减算术，而不是让 Magpie 做。
   - 现有写路径已经共用同一把 per-account 事务级 advisory lock（`magpie-binding:<accountID>`，多账号按排序后加锁防死锁）：`grantMagpieBalances`（管理员批量分发/充值）、`updateMagpieBinding`（管理员调整分组/上限）、trade 结算（`trade_intents.go` confirm：transfer/payment 双向）、`chatEnsureUserKey`/`chatRebindUserKey`（创建/改绑 Key）。这些路径都是「加锁 → 锁内重读绑定 → 调 Magpie（`limit-key`/`off-key`/`concurrency-key`）→ 写库 → 失败回滚网关 → 提交解锁」。
   - 本 change 在**既有绑定**的触发式写路径（`grantMagpieBalances`、`updateMagpieBinding`、trade 结算）上**顺带刷新缓存**：Magpie `POST /api/caller-keys/{action}` 的响应本身就返回整份 `keys` 列表（含每个 Key 的 `used`/`spend`/`quotas`），客户端方法（`SetTotalCostLimit`/`SetKeyOff`/`SetConcurrency`/`SetQuotas` 等）改为返回或附带更新后的 `AdminKey`；写路径在锁内把新 `used_cents`/`remaining_cents`/`usage_synced_at` 与上限一起落库，用户/管理员操作后无需等下一次轮询。若响应中缺失该 Key 的 `used`，以 `spend.total.cost` 兜底（`spend` 也缺则保留旧值），`remaining_cents = max(newCap - used_cents, 0)`，并置 `usage_synced_at` 不刷新（保留旧值/为空）而不是谎报新鲜。首绑/改绑为新 Key 无历史用量：只开 `quotas-key` 并写初始列 `used_cents=0`、`remaining_cents=balanceCents`、`usage_synced_at=NULL`；分组并发（`SetConcurrency`）不改 cap/used，不刷新缓存。
   - 新增统一内部 helper（例如 `applyMagpieCapChange(ctx, tx, detail, newCap)`）：持锁前提下同时做 `SetTotalCostLimit` + `SetKeyOff` + 解析响应刷新缓存，供 `updateMagpieBinding`、`grantMagpieBalances`、trade 结算、以及未来充值/支付路径复用；既有回滚路径（失败恢复旧 cap/off）保持不变。
3. **修正文案（回退 693a581 的 Magpie 误改）**：`/apps/magpie` 管理页可见文案「积分」→「余额/额度」（默认余额额度、余额上限、批量分发余额、分发余额 等），导航关键词与 `chat-app` 提示同步；`/apps/points` 积分管理页与 trade 积分概念保持不动。管理页绑定表新增「已用」「余额」（缓存字段，未同步显示 `—`）与说明；分组/绑定编辑仍改「余额上限（即 Magpie total cost 上限）」。

## Capabilities

### Modified Capabilities
- `magpie-service`: 新增「Magpie Key 可看额度（quotas）」与「余额/用量本地缓存与定时同步」Requirement；用户专属 Key 绑定与余额分发补 `quotas-key` 与缓存字段说明。
- `chat-app`: 首次绑定/改绑 Key MUST 开启 Magpie `quotas-key` 并保持原有回滚语义。

## Impact

- 数据库：迁移 `0050_magpie_usage_sync.sql`（4 列 + CHECK，可回滚 Down）。
- 后端：`server/internal/magpie/admin_client.go`（SetQuotas、AdminKey.Quotas/Spend、写动作返回更新后 AdminKey 供即时刷新缓存）、`server/internal/config/config.go`（`MAGPIE_SYNC_INTERVAL_SECONDS`）、`server/internal/httpapi/apps_magpie.go`（DTO/响应字段 + 触发式写路径刷新缓存）、`server/internal/httpapi/chat_auth.go`（创建/改绑时 SetQuotas + `quotas_enabled`）、`server/internal/httpapi/trade_intents.go`（结算持锁路径顺带刷新缓存）、新同步逻辑（`server/internal/httpapi/magpie_sync.go`）与 `server/cmd/hive/main.go` serve 循环挂载、sqlc 查询与重新生成、OpenAPI emit。
- 前端：`apps/web/src/routes/apps/magpie-manage-page.tsx`、`magpie-manage-page.test.tsx`、`apps/web/src/components/blocks/nav-items.ts`、`nav-items.test.ts`、`apps/web/src/routes/apps/chat-app.tsx`、`apps/web/src/lib/api.ts`（MagpieBinding/AccountOption 可选缓存字段）。
- 文档：`deploy/hive/env.example`（`MAGPIE_SYNC_INTERVAL_SECONDS`）、README/相关文档如有。

## Non-Goals

- 不改 Magpie 产品本身（上游 `yetone/magpie`）；只使用其 Web API（`caller-keys`、`quotas-key`、`limit-key` 等）。
- 不在 Chat 前端仓库（`fde2e-chat-client`）改余额展示；本 change 只让 Hive 后台缓存并同步真实余额与用量。
- 不改 `balance_cents` 列名/`balanceCents` JSON 字段（保持兼容），只修正文案与新增缓存字段。
- 不做 `/v1/magpie/quotas` 代理或供应商额度卡片透传（后续需要再立项）。
