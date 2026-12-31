# pay-platform Specification (delta: feat-hive-stats-rollout)

## REMOVED Requirements

### Requirement: 交易总览指标卡可跳转

(Reason: Owner 2026-12-30 统计规则——当前快照计数不做大字指标卡，改为普通事实链接行；跳转目标不变。)
(Migration: 由「交易总览事实链接行与统计卡」取代。)

## MODIFIED Requirements

### Requirement: 交易模块子导航与入口

Hive 控制台交易模块（`/pay/*`，hive 与 accounts 双入口）SHALL 在模块容器内提供常驻子导航（shadcn
`Tabs` `variant="line"` 行内页签 + `NavLink` 深链），覆盖总览 `/pay`、应用 `/pay/apps`、渠道
`/pay/channels`、订单 `/pay/orders`、对账中心 `/pay/reconciliation`、通知投递 `/pay/notifications`、
交易系统 `/pay/system` 七个页签。

#### Scenario: 从总览到渠道页

- **WHEN** 持有 `pay:read` 的账号在 `/pay` 总览点击「交易渠道」事实链接行或子导航「渠道」
- **THEN** 跳转到 `/pay/channels` 渠道列表，子导航「渠道」为激活态

#### Scenario: 详情页激活所属页签

- **WHEN** 访问 `/pay/channels/{id}` 或 `/pay/orders/{id}`
- **THEN** 子导航对应「渠道」/「订单」页签为激活态，其余页签可继续跳转

#### Scenario: 子导航在双入口可用

- **WHEN** 分别从 hive 管理端（`hive.fde2e.com/pay`）与 accounts 用户端（`account.fde2e.com/pay`）打开交易模块
- **THEN** 两个入口均渲染同一子导航且链接为各自入口内的相对路径，不产生跨域死链

## ADDED Requirements

### Requirement: 交易总览事实链接行与统计卡

`/pay` 总览 MUST 用普通事实链接行展示交易应用、交易渠道、待支付订单、终止的通知投递，点击分别跳转
`/pay/apps`、`/pay/channels`、`/pay/orders?status=UNPAID`、`/pay/notifications?status=dead`；MUST 展示
1 张可溯源统计卡「近 7 天订单」（数据来自 `GET /api/pay/stats/orders?bucket=day`，卡内迷你堆叠柱，
点击展开只读详情图表与按天明细：日期/新增/已确认/待支付/争议）；无 `series` 时不渲染卡片（与 SMS 样板一致），
接口失败时仅行内非卡片提示。`/pay/system` 汇总计数为普通事实行，不做大字 KPI 卡。

#### Scenario: 点击事实链接行到达列表
- **WHEN** 持有 `pay:read` 的账号在 `/pay` 点击「交易应用」「交易渠道」「待支付订单」「终止的通知投递」事实行
- **THEN** 分别跳转到对应列表页（待支付/终止通知带对应筛选参数）

#### Scenario: 近 7 天订单统计卡
- GIVEN `GET /api/pay/stats/orders?bucket=day` 返回近 7 天序列
- WHEN 打开 `/pay`
- THEN 显示「近 7 天订单」统计卡（汇总 + 7 天迷你堆叠柱状图），点击整卡打开只读详情对话框（完整 7 天图表 + 按天明细表），关闭回到总览

#### Scenario: 无时序不渲染
- GIVEN 后端未返回 `series`（旧接口）
- WHEN 渲染 `/pay`
- THEN 不渲染「近 7 天订单」统计卡（不显示占位图），其余区块可用
- WHEN 统计接口失败
- THEN 不渲染统计卡，仅行内非卡片提示，其余区块可用

### Requirement: 交易订单按天时序统计接口

`GET /api/pay/stats/orders` SHALL 返回订单窗口汇总 `summary{created,confirmed,unpaid,disputed}`；
`bucket=day`（仅 day，非法 400）时另返回按 UTC 日分桶（`date_trunc('day', created_at AT TIME ZONE 'UTC')`）
序列 `series[{day,created,confirmed,unpaid,disputed}]`；订单按创建日归桶、按当前 `payment_status`
归类，`created = confirmed + unpaid + disputed`；空桶省略、按 `day` 升序；桶求和恒等于同窗口 `summary`
（同一 repeatable-read 只读快照）。`from`/`to` 为 RFC3339（`to` 不含，非法或 `from>to` 400）。可见范围
与订单列表一致（admin/`pay:admin` 全量，否则仅本人拥有或被分配应用的订单），需 `pay:read`。

#### Scenario: 按天分桶且求和一致
- GIVEN 窗口内有跨日订单，含已确认/待支付/争议
- WHEN 调用 `GET /api/pay/stats/orders?bucket=day&from=...&to=...`
- THEN `series` 按天升序且省略空桶；各桶 `created/confirmed/unpaid/disputed` 求和等于同窗口 `summary`

#### Scenario: 非法参数与可见范围
- WHEN `bucket=week` 或 `from>to` 或时间非 RFC3339
- THEN 返回 400；非 admin 仅见其可见应用订单，其它账号订单不计入汇总与序列
