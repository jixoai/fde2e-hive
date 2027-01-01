# chat-app — delta

## ADDED Requirements

### Requirement: 积分接口暴露已用与剩余额度

`GET /api/chat/points/me`、`GET /api/chat/config`（`key`）与 `POST /api/chat/key/ensure` MUST 在 `balanceCents`（Magpie total cost 上限）之外返回 `usedCents`、`remainingCents`（可为 null）与 `usageSyncedAt`（可为 null）；未绑定时 `usedCents=0`、`remainingCents=0`。返回 MUST NOT 含 Key 明文（`/api/chat/key/ensure` 除外）。

#### Scenario: 已绑定用户返回用量
- GIVEN 用户上限 1000、`used_cents=33`、`remaining_cents=967`
- WHEN 调用 `/api/chat/points/me`
- THEN 返回 `balanceCents=1000`、`usedCents=33`、`remainingCents=967` 与非空 `usageSyncedAt`

#### Scenario: 未绑定用户
- GIVEN 用户尚无 Magpie 绑定
- WHEN 调用 `/api/chat/points/me`
- THEN 返回 `balanceCents=0`、`usedCents=0`、`remainingCents=0`

### Requirement: 积分按需实时刷新

`POST /api/chat/points/refresh` SHALL 使用登录者本人专属 Magpie key 调 `/v1/magpie/me`，取 `limits[]` 中 `period=total`（无则首个）的 `cost`/`costLeft` 按分四舍五入写入 `magpie_user_keys.used_cents/remaining_cents/usage_synced_at`，并返回与 `/api/chat/points/me` 相同的积分 DTO。每账号 2 秒内重复请求 MUST 返回缓存而不调上游；Magpie 未配置返回 503、上游失败返回 502 且 MUST NOT 修改缓存。

#### Scenario: 刷新取到新用量
- GIVEN 缓存 `used_cents=33`，Magpie 返回 `cost=0.40`、`costLeft=9.60`、`costLimit=10`
- WHEN 调用 `/api/chat/points/refresh`
- THEN 返回 `usedCents=40`、`remainingCents=960`，DB 缓存同步更新

#### Scenario: 节流
- GIVEN 2 秒内已成功刷新一次
- WHEN 再次调用
- THEN 返回当前缓存值且不产生新的 Magpie 请求

#### Scenario: 上游失败不改缓存
- GIVEN Magpie 不可达
- WHEN 调用刷新
- THEN 返回 502，`used_cents/remaining_cents/usage_synced_at` 保持原值

### Requirement: 积分结算按剩余额度

积分转账确认 MUST 以 `balanceCents - usedCents`（`remainingCents` 存在时同值）校验发起方余额，不足返回 400 `E_INSUFFICIENT_POINTS`；新上限 MUST NOT 低于已用；`points_ledger.balance_after_cents` MUST 记录剩余额度（新上限−已用）；充值入账账本 MUST 同样记录剩余额度。

#### Scenario: 已用后不能转出超过剩余
- GIVEN 上限 1000、已用 33（剩余 967）
- WHEN 确认 968 积分转账
- THEN 返回 400 `E_INSUFFICIENT_POINTS`，双方上限/账本/网关不变

#### Scenario: 账本记录剩余
- GIVEN 上限 1000、已用 33
- WHEN 转账 100 成功
- THEN 发起方账本 `balanceAfterCents=867`（900−33），收款方按接收后上限减自身已用记录
