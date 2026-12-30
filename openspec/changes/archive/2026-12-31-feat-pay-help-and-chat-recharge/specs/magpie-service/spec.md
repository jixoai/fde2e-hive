# magpie-service Specification Delta

## ADDED Requirements

### Requirement: 充值到账同步 Magpie 上限与用量缓存

Chat 积分充值 PAY 回调入账时，Hive MUST 在账号 `magpie-binding` 咨询锁内以绝对旧值 + 到账积分计算新上限
（超过上限 100000000 拒绝），调用 `limit-key` 与 `off-key`（新上限 >0 置 on）并在失败时回滚网关与事务；
成功后同事务更新 `magpie_user_keys.balance_cents`、按写响应刷新 `used_cents`/`remaining_cents`/`usage_synced_at`
缓存（与管理员余额分发同一 `magpieUsageCacheFromKey` 规则），审计 `chat.recharge.credited` 含
`balanceAfterCents` 不含任何 Key 明文。

#### Scenario: 充值提高上限并刷新缓存

- **GIVEN** 用户 Magpie Key 余额上限 `0` 且为 off，充值订单到账 100 积分
- **WHEN** PAY 回调验签通过
- **THEN** Magpie 收到 `limit-key` 上限 1.00 且 Key 置 on；`magpie_user_keys.balance_cents=100`；用量缓存由写响应刷新；审计 `chat.recharge.credited` 记录 `creditsCents=100`、`balanceAfterCents=100`

#### Scenario: 网关失败回滚

- **GIVEN** 入账时 Magpie 网关同步失败
- **WHEN** 回调进入入账事务
- **THEN** 事务回滚并向 PAY 返回 5xx（触发重试），`balance_cents`、`points_ledger` 与充值订单状态均不变化，网关恢复原上限与 on/off
