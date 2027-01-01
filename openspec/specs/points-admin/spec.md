# points-admin Specification

## Purpose
`/apps/points` 管理端：账户积分余额与流水的事实行展示、按天积分流转统计，以及管理员查看/调整用户可花费积分余额时的口径（只暴露余额与已用，不暴露 Magpie 内部 limit）。

## Requirements

### Requirement: 积分管理当前快照为事实行

`/apps/points`（管理员）顶部账户数/已绑定/积分总量/累计转入/累计转出/流水数 MUST 以普通事实行呈现，
MUST NOT 做成大字统计卡；MUST 展示 1 张可溯源统计卡「近 7 天积分流水」（来自 `GET /api/apps/points/stats?bucket=day`，
迷你堆叠柱：转入/转出，点击展开只读详情图表与按天明细：日期/笔数/转入/转出）；无 `series` 时不渲染统计卡
（与 SMS 样板一致），接口失败时仅行内非卡片提示、账户与流水仍可用。

#### Scenario: 事实行与统计卡
- WHEN 打开 `/apps/points`
- THEN 账户/余额类数字以普通事实行展示；「近 7 天积分流水」统计卡显示汇总与 7 天迷你堆叠柱，点击展开只读详情与按天表；无 `series` 时不渲染该卡；统计接口失败时仅行内提示且账户/流水仍可用

### Requirement: 积分统计按天流水序列

`GET /api/apps/points/stats` SHALL 接受可选 `bucket`（仅 `day`，非法 400）与 `from`/`to`（RFC3339，`to`
不含，非法或 `from>to` 400）。`bucket=day` 时响应 MUST 新增按 UTC 日分桶的
`series[{day,count,inflowCents,outflowCents}]`（空桶省略、升序）与 `rangeSummary{count,inflowCents,outflowCents}`
（同窗口 `points_ledger` 求和，二者一致）；空窗口返回 `series: []`。仅管理员可调用；既有汇总字段保持不变。

#### Scenario: 按天流水序列
- GIVEN 窗口内 `points_ledger` 有跨日转入与转出流水
- WHEN 管理员调用 `GET /api/apps/points/stats?bucket=day&from=...&to=...`
- THEN 返回按天升序的 `series`（空桶省略）与 `rangeSummary`，各桶 `count/inflowCents/outflowCents` 之和等于 `rangeSummary`

#### Scenario: 权限与参数校验
- WHEN 非管理员调用 `stats?bucket=day` 或传 `bucket=week`/`from>to`
- THEN 非管理员 403；非法参数 400

### Requirement: 积分管理按余额展示

`/apps/points` 账户积分与流水页 MUST 展示余额（`balance_cents`，可花费）与流水后的余额（`balance_after_cents`），
说明文案 MUST NOT 出现「上限 / cap / Magpie total cost」；`/apps/points/stats` 的 `totalPointsCents` 为全部绑定余额之和。
`/api/apps/magpie/bindings` 与 accounts 选项 MUST 只返回余额（`balanceCents`，语义=余额）、`usedCents`、`usageSyncedAt`
与分组/并发/掩码，不再返回 `remainingCents`；`defaultBalanceCents` 语义为「新绑定用户的初始余额」，只在首次绑定（`/api/chat/key/ensure`）时使用；
调整绑定只改分组（未提供 `balanceCents`）时必须保留现有余额。

#### Scenario: 绑定列表只显示余额与已用
- GIVEN 用户余额 967、已用 33
- WHEN 管理员查询 `/api/apps/magpie/bindings`
- THEN 项含 `balanceCents=967`、`usedCents=33`、无 `remainingCents`；`/apps/magpie` 表头为「余额 / 已用 / 并发」，不再有「余额上限 / 上限」列

#### Scenario: 积分账户列表展示余额
- GIVEN 用户绑定余额 967
- WHEN 管理员查看 `/apps/points` 账户积分
- THEN 显示 967 积分（余额），页面说明不提「上限」
