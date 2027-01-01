# magpie-service — delta

## ADDED Requirements

### Requirement: Magpie limit 仅为内部派生（余额 + 已用）

Hive 对 Magpie 的唯一用途是替代 new-api 的网关：对用户与管理员暴露的积分语义只有**余额**（可花费）与
已用；Magpie 的 total cost 上限 MUST 仅作为 Hive 内部派生值在每次余额写路径后下发：
`limit = balance + used`（`balance>0` 时 `on-key`；`balance<=0` 时 `off-key`；派生 limit 为 0 分时按 Magpie
要求下发最小正数 0.0001，例如余额与已用都为 0）。
公开接口、管理 API 描述、管理端页面、CLI 帮助、契约文档 MUST NOT 出现「积分上限 / 余额上限 / Magpie cost 上限 /
total cost 上限」等概念（并发上限除外，它是用户可感知限制）。

#### Scenario: 余额变化派生 limit
- GIVEN 用户余额 967、已用 33（Magpie 当前 limit 10.00）
- WHEN 管理员 grant 余额 +100（余额 1067）
- THEN 下发 Magpie `limit-key` cost = (1067+33)/100 = 11.00 且 `on-key`；Hive `balance_cents=1067`；绑定列表只显示余额 1067/已用 33/并发

#### Scenario: 余额清零置 off
- GIVEN 用户余额 100、已用 20
- WHEN 转账/管理 set 后余额变为 0
- THEN 下发 `limit-key` (0+20)/100 = 0.20 并 `off-key`；`balance_cents=0`；GET 积分返回余额 0
  （当余额与已用都为 0 时 limit 为 0 分，下发最小正数 0.0001）

#### Scenario: 仅改分组保留余额
- GIVEN 用户余额 750、已用 0，管理员把绑定分组从 normal 改到 vip（vip 的 defaultBalanceCents=1000）
- WHEN 调用绑定 patch 且未提供 `balanceCents`
- THEN `balance_cents` 保持 750、下发 limit 7.50；`defaultBalanceCents` 只在首次绑定时使用

#### Scenario: 管理员文案不再提 Magpie 上限
- GIVEN `/apps/magpie` 绑定表、编辑弹窗、分组表单、批量分发卡片与 CLI `hive magpie balances|bindings` 帮助
- WHEN 打开页面或查看 CLI 帮助
- THEN 文案只出现「余额 / 已用 / 初始余额 / 并发上限」，不出现「余额上限 / 积分上限 / Magpie total cost 上限 / cost 上限」

### Requirement: 用量缓存与定时同步写已用与 costLeft 余额

`magpie_user_keys` MUST 保留 `used_cents` 与 `usage_synced_at` 作为用量缓存、`balance_cents` 作为可花费余额
（迁移 0064 删除 `remaining_cents`）。定时同步从 Magpie `used.cost`（缺失用 `spend.total.cost`）写 `used_cents`，
并在存在 total limit（`used != null && costLimit > 0`）时写 `balance_cents = costLeft`；无 limit 时只写 used
（余额不变）。`quotas-key` 自愈与写路径锁语义不变。写路径的用量缓存刷新只写 used，余额由写路径按余额 ± 金额
单独写。

#### Scenario: 定时同步更新已用与余额
- GIVEN 某绑定 Key 的 Magpie `used.cost=1.23`、`costLimit=5`、`costLeft=3.77`
- WHEN 定时同步执行一轮
- THEN 该绑定 `used_cents=123`、`balance_cents=377`、`usage_synced_at` 更新

#### Scenario: costLeft 为零的 off 语义
- GIVEN 某绑定余额 0、已用 20（下发 limit = 0.20）
- WHEN 定时同步执行一轮
- THEN 同步只刷新用量/余额（costLeft 0）；网关因 costLeft 0 已拒绝继续消费，同步不额外调用 off-key

#### Scenario: 写响应缺 used 保留旧值
- GIVEN 写路径的 Magpie 响应缺失该 Key 的 `used`
- WHEN 刷新用量缓存
- THEN `used_cents` 取 `spend.total.cost` 兜底（也缺则保留旧值），`usage_synced_at` 不刷新；余额仍由写路径按余额语义更新
