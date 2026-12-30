# magpie-service Specification (delta: fix-magpie-balance-sync)

## MODIFIED Requirements

### Requirement: 用户专属 Key 绑定与余额分发

Hive SHALL 记录每个用户唯一的专属 Magpie Key 绑定（加密保存 Key、分组、余额上限 `balanceCents`）。
管理员查询绑定 MUST 只返回掩码；调整绑定 MUST 同步 Magpie 并发（`concurrency-key`）、total cost
上限（`limit-key`）与 on/off（`off-key`：余额≤0 置 off，>0 置 on），Magpie 调用或 DB 事务失败时
MUST 回滚到先前网关设置（concurrency/cost/off）。批量分发余额 MUST 按 `groupKey` 或 `accountIds`
二选一，`mode=add` 累加、`mode=set` 设值并逐用户返回成功/失败；DB 事务失败时 MUST 回滚已改的
网关上限与 on/off 状态。`limit-key` 是绝对值设置，`balanceCents` 为 total cost 上限非余额；创建/改绑 MUST 调 `quotas-key` 开启「可看额度」；`/apps/magpie` 文案用「余额/额度」。

#### Scenario: 向分组分发余额
- GIVEN 普通组有 2 个用户 Key，当前余额上限 $0 且 Key 为 off
- WHEN 管理员 `grant` `groupKey=normal, amountCents=500, mode=set`
- THEN 两个 Magpie Key 的 total cost 上限变为 5.00 且置为 on，Hive 绑定余额变为 500 分，返回 succeeded=2。

#### Scenario: 累加与上限校验
- GIVEN 某用户 Key 在 $5.00 上限基础上
- WHEN 管理员 `grant` `accountIds=[user], amountCents=750, mode=add`
- THEN 该用户余额上限变为 7.50、Magpie limit 同步更新且 Key 保持 on；超过上限（$1,000,000.00）的用户返回失败项。

#### Scenario: $0 默认额度禁止消费
- GIVEN 普通组默认 `defaultBalanceCents=0`
- WHEN 用户首次绑定创建 Magpie Key
- THEN Magpie Key 被设置最小正数 total cost 上限（0.0001）并被置为 off。

#### Scenario: 绑定更新失败回滚网关设置
- GIVEN 某用户 Key 当前并发 8、余额上限 $0 且为 off
- WHEN 管理员调整其分组为 vip（并发 6、默认 $10）但后续 Magpie 调用失败
- THEN 返回 502，且该 Magpie Key 的 concurrency 与 on/off 被恢复。

#### Scenario: 余额分发落库失败回滚网关上限
- GIVEN 某用户余额上限 $5.00 且 Key 为 on
- WHEN 批量分发累加 $1 在写数据库/审计阶段失败（事务回滚）
- THEN Hive 绑定余额保持 500 分，Magpie cost 上限恢复为 $5.00 且 on/off 恢复。

#### Scenario: 分发到零余额置 off
- GIVEN 某用户 Key 当前余额 $5 且为 on
- WHEN 管理员 `grant` `amountCents=0, mode=set`
- THEN Magpie Key 被置为 off，total cost 上限保留最小正数。

#### Scenario: 同名 Key 仍按掩码匹配
- GIVEN Magpie 已存在同名旧 Key `alice`
- WHEN `add-key` 新增同名 Key 并返回新 secret
- THEN 客户端按掩码匹配到新 Key 的 id，而不是按名称返回旧 Key。

#### Scenario: 上限为绝对值与文案口径
- GIVEN 绑定上限 `balanceCents=500` 且 `limit-key` 提交的是完整绝对值而非增量
- WHEN 将上限调整为 `mode=add` 100 或 `mode=set` 300
- THEN Magpie 收到的 total cost 上限分别为 6.00 / 3.00（Hive 持锁计算 `旧上限 ± amount`，不依赖 `reset-limit-key`）；`/apps/magpie` 显示「余额/额度」而非「积分」，`/apps/points` 交易积分不受影响。

## ADDED Requirements

### Requirement: Magpie Key 可看额度（quotas）

Hive 创建专属 Key（首次绑定与改绑）MUST 在 limit-key/off-key 后调用 `POST /api/caller-keys/quotas-key {key, quotas:true}`
开启「可看额度」，失败走孤儿清理/回滚且不落库 quotas=false 的绑定；绑定记录 `magpie_user_keys.quotas_enabled`；
定时同步发现 Magpie `quotas=false` 时 MUST 补设并在成功后置 `quotas_enabled=true`，单 Key 补设失败只告警不阻断。

#### Scenario: 首次绑定开启 quotas 并持久化
- GIVEN 未绑定用户首次调用 `POST /api/chat/key/ensure` 创建专属 Key
- WHEN Magpie Key 创建后依次设置上限与 on/off
- THEN 调用 `POST /api/caller-keys/quotas-key {key, quotas:true}`，绑定写入 `quotas_enabled=true`。

#### Scenario: quotas-key 失败清理孤儿
- GIVEN Magpie 服务可用但 `quotas-key` 调用失败
- WHEN 首次绑定或改绑创建专属 Key
- THEN 返回 502，刚创建的 Magpie Key 被删除/回滚且 Hive 不持久化 quotas=false 的绑定。

#### Scenario: 同步自愈 quotas=false
- GIVEN 已绑定 Key 在 Magpie 侧 `quotas=false`
- WHEN 定时同步拉取 `/api/caller-keys`
- THEN 补调 `quotas-key {key, quotas:true}`，成功后置 `quotas_enabled=true`；单 Key 失败仅 Warn 不阻断其它 Key。

### Requirement: 余额/用量本地缓存与定时同步

`magpie_user_keys` MUST 增 `quotas_enabled`、`used_cents`、`remaining_cents`（nullable）与 `usage_synced_at`（迁移 0050）；定时轮询只是兜底（`MAGPIE_SYNC_INTERVAL_SECONDS` 默认 300，范围 30–86400，serve 启动即跑一轮）；既有绑定的写路径（绑定更新/批量分发/trade 结算）MUST 在 per-account advisory lock 内调 Magpie 后即时刷新 `used_cents`/`remaining_cents`/`usage_synced_at`；首绑/改绑为新 Key 无历史用量：只开 `quotas-key` 并写 `used_cents=0`、`remaining_cents=balanceCents`、`usage_synced_at=NULL`；`limit-key` 为绝对值、无计算型增量，`reset-limit-key` 仅重置已用计数不可当充值，增量由 Hive 持锁自算；管理面只读透出上述四字段。

#### Scenario: 正常同步换算
- GIVEN 启用服务上某绑定 Key 的 `used` 含 `cost:1.23`、`costLeft:3.77`
- WHEN 定时同步执行一轮
- THEN 该绑定 `used_cents=123`、`remaining_cents=377`、`usage_synced_at` 更新为当前时间。

#### Scenario: 缺失字段兜底
- GIVEN 某 Key 无 `used` 但 `spend.total.cost=2.5`，另一 Key 有 `used.cost` 但无 `costLeft`
- WHEN 定时同步执行
- THEN 前者 `used_cents=250` 且 `remaining_cents` 保持 NULL；后者 `remaining_cents` 保持 NULL。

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
- GIVEN 管理员 `grant` 分发余额、`updateMagpieBinding` 调整分组/上限或 trade 结算成功（既有绑定）
- WHEN 该写路径在 per-account advisory lock 内调用 Magpie `limit-key`/`off-key` 等并拿到返回的最新 `AdminKey`
- THEN 同事务写入新的 `used_cents`/`remaining_cents`（来自响应 `used.cost`/`costLeft`）与 `usage_synced_at=now()`，无需等待下一轮定时轮询；新上限由 Hive 持锁以 `旧上限 ± amount` 计算后作绝对值 `limit-key` 下发，不调用 `reset-limit-key`（它只重置已用计数、不可当充值）。

#### Scenario: 写响应缺 used 推算余额且不谎报同步时间
- GIVEN 持锁写路径的 Magpie 写响应缺失该 Key 的 `used`
- WHEN 刷新缓存
- THEN `used_cents` 取 `spend.total.cost` 兜底（`spend` 也缺则保留旧值），`remaining_cents = max(newCap - used_cents, 0)`，`usage_synced_at` 不刷新（保留旧值/为空）；定时轮询兜底随后补齐真实 `used`/`costLeft` 与同步时间。
