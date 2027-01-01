# chat-points-wallet-balance — 积分＝Hive 钱包余额，Magpie 仅为内部派生

## 背景

Owner 2027-01-02 指出：上一版（chat-points-remaining-usage）仍把积分语义写成「Magpie total cost 上限 − 已用」，
在公开接口与界面暴露了「积分上限 / 余额上限 / Magpie cost 上限」概念——这是 Magpie 的私有概念，不该给用户看；
对 Hive 而言 Magpie 只是 new-api 的替代品，用户想充值多少就充值多少，唯一可感知的限制是并发数。

## 改什么

1. **积分即以可花费余额为准**：迁移 0064 把 `magpie_user_keys.balance_cents` 重定义为钱包余额（取旧剩余值
   `remaining_cents`；无剩余按 `max(old balance − used, 0)` 兜底），删除 `remaining_cents` 列。
2. **公开 DTO**：`/api/chat/points/me`、`/api/chat/config`（key）、`/api/chat/key/ensure`、转账 confirm 的
   `points` 只返回 `balanceCents`（= 余额/已用后剩余，语义与前版 remainingCents 相同）、`usedCents`、
   `usageSyncedAt`、分组/并发；**删除 `remainingCents` 字段**，所有文案去掉「上限/cap/Magpie cost 上限」。
3. **充值/转账/管理分发都是余额记账**：充值到账 `balance += credits`；转账确认校验 `balance >= amount`、
   `from.balance -= amount`、`to.balance += amount`；管理端 grant `mode=add|set` 与绑定 patch 直接改余额；
   账本 `balance_after_cents`、充值订单 `credited_balance_after_cents`、审计 `balanceAfterCents` 全部记录余额。
4. **Magpie limit 仅为内部派生**：每次余额变化后下发 `limit-key` = 余额 + 已用（`balance <= 0` 映射最小正数
   并 `off-key`，`> 0` 置 on）；内部函数 `applyMagpieLimitChange`（`limit = 余额 + 已用`）只存在于服务端，文档注明「仅内部派生，不是用户概念」。
5. **同步/刷新写 used + balance（costLeft）**：`POST /api/chat/points/refresh` 与定时同步从 Magpie 记录同时写
   `used_cents = cost` 与 `balance_cents = costLeft`（无 total limit 时只写 used，balance 不变）；刷新在调
   Magpie 前取 DB clock 快照，缓存写入受 `updated_at < snapshot_at` 与 `usage_synced_at < snapshot_at` 双守卫（并以快照写 `usage_synced_at`）。聊天消耗因此会按 costLeft 下降，余额随时可见。
   写路径（转账/充值/分发/调整绑定）先读网关最新 costLeft 作为操作前余额（读不到回退本地行），再按余额 ± 金额
   计算并下发 limit = 余额 + used。`remaining_cents` 列不存在后不再写。管理端分组默认额度改名「新绑定初始余额」
   并按余额语义使用。
6. **管理端界面/CLI/契约/规格**：`/apps/magpie` 去掉「余额上限 / Magpie total cost 上限 / cost 上限」文案，
   只显示余额/已用/并发（并发仍叫并发上限，是用户可感知限制）；CLI help、OpenAPI description、
   `docs/contract.md`、`openspec/specs` 同步，错误码改用 `E_POINTS_BALANCE_TOO_LARGE`（仅用于单账号余额硬顶
   100000000 分的内部保护，文案不再提 Magpie）。

## Capabilities

### Modified Capabilities
- `chat-app`：积分 DTO 与结算/充值/刷新改为余额语义（删 remainingCents、删「上限」文案）。
- `magpie-service`：绑定/grant/同步改为余额语义，limit = 余额+已用 仅内部派生。
- `points-admin`：积分管理页面列名与说明改为余额，不再提 Magpie 上限。

## Impact

- Hive：迁移 `0064_points_wallet_balance.sql`、`server/internal/httpapi/{chat_comm_shared,chat_points,chat_auth,chat_recharge,apps_magpie,magpie_sync,magpie_settlement,apps_points_admin}.go`、
  `server/internal/db/queries/{magpie,points}.sql` + sqlcgen、`server/api/openapi.json`、`cli/internal/cmd/magpie.go` 与 generated、
  `apps/web/src/{lib/api.ts,routes/apps/magpie-manage-page.tsx,...}`、`docs/contract.md`、相关 `_test.go`。
- chat-client：`availablePoints` 直接取 `balanceCents`；账号弹窗删除「积分上限」行与「Magpie cost 上限」提示；
  i18n `hiveKeyCap`/`hiveKeyTopUpHint` 删除；探针同步；生产 bundle 重建部署。
