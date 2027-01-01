# chat-app — delta

## REMOVED Requirements

### Requirement: 积分接口暴露已用与剩余额度
**Reason**: 被「积分接口暴露余额与已用」取代——`balanceCents` 改为可花费余额，删除 `remainingCents` 与「上限」语义。
**Migration**: 客户端改读 `balanceCents`（余额）+ `usedCents`。

### Requirement: 积分按需实时刷新
**Reason**: 被「积分按需刷新写余额与已用」取代——refresh 同时写 `balance_cents = costLeft`，并加双守卫。
**Migration**: 无需迁移，接口路径与节流规则不变。

### Requirement: 积分结算按剩余额度
**Reason**: 被「积分结算按余额」取代——按余额校验/记账，不再有「上限 − 已用」的剩余额度概念。
**Migration**: 账本 `balance_after_cents` 直接记录操作后余额。

## ADDED Requirements

### Requirement: 积分接口暴露余额与已用

`GET /api/chat/points/me`、`GET /api/chat/config`（`key`）、`POST /api/chat/key/ensure` 与转账 confirm 的 `points`
MUST 以 `balanceCents` 返回**可花费余额**（分），并返回 `usedCents` 与 `usageSyncedAt`；响应 MUST NOT 再含
`remainingCents` 或任何「上限 / cap」字段或文案。未绑定账号 `balanceCents=0`、`usedCents=0`、`usageSyncedAt=null`。
返回 MUST NOT 含 Key 明文（`/api/chat/key/ensure` 除外）。

#### Scenario: 已绑定用户返回余额
- GIVEN 迁移后用户 `balance_cents=967`（原上限 1000 − 已用 33）、`used_cents=33`
- WHEN 调用 `/api/chat/points/me`
- THEN 返回 `balanceCents=967`、`usedCents=33` 与非空 `usageSyncedAt`，JSON 不含 `remainingCents` 与任何含「上限」的字段说明

#### Scenario: 未绑定用户
- GIVEN 用户尚无 Magpie 绑定
- WHEN 调用 `/api/chat/points/me`
- THEN 返回 `balanceCents=0`、`usedCents=0`、`usageSyncedAt=null`

### Requirement: 积分按需刷新写余额与已用

`POST /api/chat/points/refresh` SHALL 用本人专属 Magpie key 调 `/v1/magpie/me`，取 `period=total`（无则首个，
`costLimit>0`）的 `cost`/`costLeft` 按分四舍五入写 `used_cents`/`balance_cents`，并以调上游前的 DB 快照写
`usage_synced_at`（聊天消耗因此降低余额）。缓存写入 MUST 受 `updated_at < snapshot_at` 与
`usage_synced_at < snapshot_at` 双守卫（见场景）。响应 MUST 同 `/api/chat/points/me` 的 DTO；2 秒内重复请求返回缓存；
未配置/无绑定 503、上游失败 502 且不改缓存。

#### Scenario: 刷新取到新用量
- GIVEN 缓存 `used_cents=33`、余额 967，Magpie 返回 `cost=0.40`、`costLeft=9.60`、`costLimit=10`
- WHEN 调用 `/api/chat/points/refresh`
- THEN 返回 `usedCents=40`、`balanceCents=960`（余额＝costLeft），`usage_synced_at` 更新为快照时间，JSON 不含 `remainingCents`

#### Scenario: 旧快照不覆盖新缓存
- GIVEN 后台同步先取快照 t1、refresh 后取快照 t2 并已按 t2 写缓存
- WHEN 后台同步带着 t1 的结果写入
- THEN 缓存保持 t2 的 `used_cents`/`balance_cents`/`usage_synced_at`，旧写入匹配 0 行被跳过

#### Scenario: 节流与上游失败
- GIVEN 2 秒内已成功刷新一次或 Magpie 不可达
- WHEN 再次调用
- THEN 窗口内返回当前缓存且不发新请求；上游失败返回 502 且 `used_cents`/`usage_synced_at`/`balance_cents` 保持原值

### Requirement: 积分结算按余额

充值回调、转账确认、管理员 grant 与绑定 patch MUST 直接增减 `balance_cents`，且账本/充值订单/审计 MUST 记录操作后的余额
（`balance_after_cents`、`credited_balance_after_cents`、`balanceAfterCents`），不再记录任何「上限」。操作前余额 MUST 取 Magpie
网关最新 `costLeft`（读不到回退本地行），内部派生 limit = 余额 + used，余额 ≤ 0 则 off-key。单账号余额硬顶 100000000 分，
超出返回 `E_POINTS_BALANCE_TOO_LARGE`（文案「超出单账号最大记账值」，不提 Magpie）。

#### Scenario: 已用后不能转出超过余额
- GIVEN 余额 967、已用 33
- WHEN 确认 968 积分转账
- THEN 返回 400 `E_INSUFFICIENT_POINTS`，双方余额/账本/网关不变

#### Scenario: 转账后余额与账本
- GIVEN 发起方余额 967、收款方余额 10
- WHEN 转账 100 成功
- THEN 发起方 `balanceCents=867`、收款方 `balanceCents=110`；发起方账本 `balanceAfterCents=867`、收款方 `balanceAfterCents=110`；confirm 返回 `points.balanceCents=867`、`usedCents` 不变

#### Scenario: 充值只加余额
- GIVEN 用户余额 0、已用 33
- WHEN 充值订单到账 100 积分
- THEN `balance_cents=100`；账本 `reason=recharge` 行 `balance_after_cents=100`；`credited_balance_after_cents=100`；审计 `creditsCents=100`、`balanceAfterCents=100`

#### Scenario: 管理员分发余额
- GIVEN 某用户余额 500
- WHEN 管理员 grant `amountCents=750, mode=add`
- THEN 该用户 `balanceCents=1250`（超过 100000000 的用户返回失败项且不改动）

#### Scenario: 操作前余额取网关 costLeft
- GIVEN 本地行余额 500、已用 0，Magpie 网关 `costLeft=9.30`（930 分）
- WHEN 管理员 grant `amountCents=100, mode=add`
- THEN 该用户 `balanceCents=1030`（930 + 100）、已用不变，内部 limit = 1030 + 0

#### Scenario: 只改分组保留余额
- GIVEN 用户余额 967、已用 33
- WHEN 调用绑定 patch 只改 `groupKey`（或分组带来的并发，未提供 `balanceCents`）
- THEN `balance_cents` 仍为 967，仅分组与并发下发变化
