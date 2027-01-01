# chat-points-remaining-usage — Chat 积分暴露已用/剩余并按剩余结算

## 背景

Owner 2027-01-01 反馈 Chat 对话后「积分一直不掉」。生产实测：Magpie `hive-gaubee` key 累计 `used.cost=$0.3335`（33 分），Hive 缓存 `used_cents=33`、`remaining_cents=967`，同步每 5 分钟正常；但 `/api/chat/points/me`、`/api/chat/config`、`/api/chat/key/ensure` 只返回 `balanceCents`（= `balance_cents` = Magpie total cost 上限 = 1000），Chat 无法显示剩余。转账 confirm 也按上限校验，账本按上限记录。

## 改什么

1. **暴露用量字段**：上述三个接口在 `balanceCents` 外返回 `usedCents`、`remainingCents`（nullable）、`usageSyncedAt`（nullable）；`balanceCents` 语义不变（Magpie total cost 上限）。
2. **按需刷新**：新增 `POST /api/chat/points/refresh`，用登录者本人专属 key 调 Magpie `/v1/magpie/me`，解析 `limits[]`（`period=total`，无则首个）的 `cost`/`costLeft` 为分，写入 `used_cents`/`remaining_cents`/`usage_synced_at` 并返回积分 DTO；每账号 2 秒节流（节流内返回缓存）；Magpie 未配置/失败返回 503/502 且不改缓存。
3. **按剩余结算**：转账 confirm 以 `balanceCents - usedCents` 校验发起方余额；新上限不得低于已用；`points_ledger.balance_after_cents` 记录剩余（上限−已用）；充值入账账本同样记录剩余。

## Capabilities

### Modified Capabilities
- `chat-app`：新增「积分接口暴露已用/剩余」「积分按需刷新」「积分结算按剩余额度」Requirements。

## Impact

- `server/internal/httpapi/chat_comm_shared.go`、`chat_points.go`、`chat_auth.go`、`chat_recharge.go`、`server/internal/magpie`（复用 `Me`）、`server/api/openapi.json`、相关 `_test.go`。
- 无迁移；`balance_cents` 不变，仅新增只读字段与结算口径。
