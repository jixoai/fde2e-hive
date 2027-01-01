# magpie-service — delta

## REMOVED Requirements

### Requirement: 用户专属 Key 绑定与余额分发
**Reason**: 「余额」原指 total cost 上限；改为可花费余额后由「用户专属 Key 绑定与余额账务」取代（回滚/quotas/掩码场景已迁入）。
**Migration**: 读 `balanceCents` 即余额；`defaultBalanceCents` 只用于首次绑定。

### Requirement: 余额/用量本地缓存与定时同步
**Reason**: 迁移 0064 删除 `remaining_cents`，`balance_cents` 改为可花费余额；由「余额与用量本地缓存及定时同步」取代。
**Migration**: 迁移 0064 一次性把 `remaining_cents` 折叠成 `balance_cents`；读写方不再使用 `remaining_cents`。

### Requirement: 充值到账同步 Magpie 上限与用量缓存
**Reason**: 充值只会增加余额，Magpie limit 改为内部派生 `余额 + 已用`；由「充值到账同步内部 limit 与用量缓存」取代。
**Migration**: 无需迁移，回调路径与幂等语义不变。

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
- THEN 文案只出现「余额 / 已用 / 初始余额 / 并发」，不出现「余额上限 / 积分上限 / Magpie total cost 上限 / cost 上限」

### Requirement: 用户专属 Key 绑定与余额账务

Hive SHALL 记录每个用户唯一的专属 Magpie Key 绑定（加密保存 Key、分组、可花费余额 `balanceCents`）。
管理员查询绑定 MUST 只返回掩码；调整绑定 MUST 同步 Magpie 并发（`concurrency-key`）、内部派生 total cost limit
（`limit-key` = 余额 + 已用）与 on/off（`off-key`：余额≤0 置 off，>0 置 on），Magpie 调用或 DB 事务失败时
MUST 回滚到先前网关设置（concurrency/limit/off）。批量分发 MUST 按 `groupKey` 或 `accountIds` 二选一，`mode=add`
累加余额、`mode=set` 设余额并逐用户返回成功/失败；DB 事务失败时 MUST 回滚已改的网关 limit 与 on/off。`limit-key`
是绝对值设置；创建/改绑 MUST 调 `quotas-key` 开启「可看额度」；单账号余额硬顶 100000000 分（文案只说「单账号最大记账值」）。

#### Scenario: 向分组分发余额
- GIVEN 普通组有 2 个用户 Key，当前余额 $0 且 Key 为 off
- WHEN 管理员 `grant` `groupKey=normal, amountCents=500, mode=set`
- THEN 两个用户 `balance_cents=500`，Magpie Key 内部 limit 变为 5.00 且置为 on，返回 succeeded=2

#### Scenario: 累加与余额硬顶
- GIVEN 某用户余额 500
- WHEN 管理员 `grant` `accountIds=[user], amountCents=750, mode=add`
- THEN 该用户 `balance_cents=1250`、Magpie limit 同步为 (1250+used)/100 且 Key 保持 on；超过 100000000 分的用户返回失败项且余额不变

#### Scenario: $0 默认额度禁止消费
- GIVEN 普通组默认 `defaultBalanceCents=0`
- WHEN 用户首次绑定创建 Magpie Key
- THEN Magpie Key 被设置最小正数 total cost limit（0.0001）并被置为 off，Hive `balance_cents=0`

#### Scenario: 绑定更新失败回滚网关设置
- GIVEN 某用户 Key 当前并发 8、余额 $0 且为 off
- WHEN 管理员调整其分组为 vip（并发 6、默认 $10）但后续 Magpie 调用失败
- THEN 返回 502，且该 Magpie Key 的 concurrency 与 on/off 被恢复。

#### Scenario: 余额分发落库失败回滚网关 limit
- GIVEN 某用户余额 $5.00 且 Key 为 on
- WHEN 批量分发累加 $1 在写数据库/审计阶段失败（事务回滚）
- THEN Hive 绑定余额保持 500 分，Magpie limit 恢复为 (500+used)/100 且 on/off 恢复。

#### Scenario: 分发到零余额置 off
- GIVEN 某用户 Key 当前余额 $5 且为 on
- WHEN 管理员 `grant` `amountCents=0, mode=set`
- THEN Magpie Key 被置为 off，Hive `balance_cents=0`，limit 保留 (0+used)/100（为 0 分时下发 0.0001）。

#### Scenario: 同名 Key 仍按掩码匹配
- GIVEN Magpie 已存在同名旧 Key `alice`
- WHEN `add-key` 新增同名 Key 并返回新 secret
- THEN 客户端按掩码匹配到新 Key 的 id，而不是按名称返回旧 Key。

#### Scenario: 绝对值下发与文案口径
- GIVEN 绑定余额 `balanceCents=500`、已用 0 且 `limit-key` 提交的是完整绝对值而非增量
- WHEN 将余额调整为 `mode=add` 100 或 `mode=set` 300
- THEN Magpie 收到的 total cost limit 分别为 6.00 / 3.00（Hive 持锁计算 `新余额 + used`，不依赖 `reset-limit-key`）；`/apps/magpie` 显示「余额 / 已用」而非「上限 / 额度」，`/apps/points` 交易积分不受影响。

### Requirement: 余额与用量本地缓存及定时同步

`magpie_user_keys` MUST 保留 `quotas_enabled`、`used_cents`、`usage_synced_at` 用量缓存与 `balance_cents` 可花费余额
（迁移 0064 删除 `remaining_cents`）。写路径 MUST 在 per-account advisory lock 内调 Magpie 后即时刷新 `used_cents`，
余额由写路径按余额 ± 金额单独写。缓存写入 MUST 受 `updated_at < snapshot_at` 与 `usage_synced_at < snapshot_at`
双守卫，并以调上游前的 DB 快照写 `usage_synced_at`。定时轮询兜底（`MAGPIE_SYNC_INTERVAL_SECONDS` 默认 300，
范围 30–86400，启动即跑一轮）从 `used.cost`（缺失用 `spend.total.cost`）写 `used_cents`，存在 total limit 时
写 `balance_cents = costLeft`。

#### Scenario: 首绑初始余额
- GIVEN 用户首次绑定或改绑到新 Key（新 Key 无历史用量）
- WHEN 绑定落库
- THEN 调 `quotas-key` 开启「可看额度」，写 `used_cents=0`、`balance_cents=初始余额`、`usage_synced_at=NULL`

#### Scenario: 正常同步换算
- GIVEN 启用服务上某绑定 Key 的 `used` 含 `cost:1.23`、`costLeft:3.77`
- WHEN 定时同步执行一轮
- THEN 该绑定 `used_cents=123`、`balance_cents=377`、`usage_synced_at` 更新为快照时间。

#### Scenario: 缺失字段兜底
- GIVEN 某 Key 无 `used` 但 `spend.total.cost=2.5`，另一 Key 有 `used.cost` 但无 `costLeft`
- WHEN 定时同步执行
- THEN 前者 `used_cents=250` 且 `balance_cents` 保持原值；后者 `balance_cents` 保持原值。

#### Scenario: 单服务失败不影响其它
- GIVEN 两个启用服务 A、B，A 不可达
- WHEN 定时同步执行
- THEN 仅 Warn 记录 A 失败，B 的绑定缓存正常更新；A 的绑定保留旧缓存且 API 仍正常返回。

#### Scenario: 无绑定或已删 Key 忽略
- GIVEN Magpie 返回的 Key 在本地无绑定，或本地绑定对应的 Key 已不存在
- WHEN 定时同步执行
- THEN 分别忽略新增 Key、保留本地绑定旧缓存不报错。

#### Scenario: 定时参数与启动首轮
- GIVEN `MAGPIE_SYNC_INTERVAL_SECONDS` 未设置或超出 30–86400
- WHEN hive serve 启动
- THEN 未设置取默认 300；越界或非整数按配置校验错误拒绝启动；启动立即执行一轮同步，之后按周期 ticker 执行并在 ctx 取消时退出。

#### Scenario: 持锁写路径即时刷新
- GIVEN 管理员 `grant` 分发余额、`updateMagpieBinding` 调整分组/余额或 trade 结算成功（既有绑定）
- WHEN 该写路径在 per-account advisory lock 内调用 Magpie 并拿到返回的最新 `AdminKey`
- THEN 同事务写入 `used_cents`（来自响应 `used.cost`，缺失按 `spend.total.cost` 兜底）与 `usage_synced_at`，余额由写路径按余额 ± 金额单独写；新 limit 由 Hive 持锁以 `新余额 + used` 计算后作绝对值 `limit-key` 下发，不调用 `reset-limit-key`。

#### Scenario: 写响应缺 used 且不谎报同步时间
- GIVEN 持锁写路径的 Magpie 写响应缺失该 Key 的 `used`
- WHEN 刷新缓存
- THEN `used_cents` 取 `spend.total.cost` 兜底（`spend` 也缺则保留旧值），`usage_synced_at` 不刷新（保留旧值/为空）；余额仍由写路径按余额语义更新。

#### Scenario: 旧快照不覆盖新缓存
- GIVEN 后台同步先取快照 t1（未改 `updated_at`），refresh 后取快照 t2 并按 t2 写缓存
- WHEN 后台同步带着 t1 的结果写入
- THEN 该写入匹配 0 行被跳过，缓存保持 t2 的 `used_cents`/`balance_cents`/`usage_synced_at`

### Requirement: 充值到账同步内部 limit 与用量缓存

Chat 积分充值 PAY 回调入账时，Hive MUST 在账号 `magpie-binding` 咨询锁内以操作前余额（网关最新 `costLeft`，读不到
回退本地余额）加/减到账积分计算新余额（超过 100000000 拒绝），按 `新余额 + used` 内部派生 limit 并调 `limit-key`
与 `off-key`（新余额 >0 置 on），失败时回滚网关与事务；成功后同事务更新 `magpie_user_keys.balance_cents`、按写响应
刷新 `used_cents`/`usage_synced_at` 缓存（与管理员余额分发同一规则），审计 `chat.recharge.credited` 含
`balanceAfterCents` 不含任何 Key 明文。

#### Scenario: 充值提高内部 limit 并刷新缓存
- GIVEN 用户余额 `0`、已用 0 且 Key 为 off，充值订单到账 100 积分
- WHEN PAY 回调验签通过
- THEN Magpie 收到 `limit-key` limit 1.00 且 Key 置 on；`magpie_user_keys.balance_cents=100`；用量缓存由写响应刷新；审计 `chat.recharge.credited` 记录 `creditsCents=100`、`balanceAfterCents=100`

#### Scenario: 网关失败回滚
- GIVEN 入账时 Magpie 网关同步失败
- WHEN 回调进入入账事务
- THEN 事务回滚并向 PAY 返回 5xx（触发重试），`balance_cents`、`points_ledger` 与充值订单状态均不变化，网关恢复原 limit 与 on/off
