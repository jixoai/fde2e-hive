# pay-platform Specification (delta: fix-hive-pay-nav)

## ADDED Requirements

### Requirement: 交易模块子导航与入口

Hive 控制台交易模块（`/pay/*`，hive 与 accounts 双入口）SHALL 在模块容器内提供常驻子导航（shadcn
`Tabs` `variant="line"` 行内页签 + `NavLink` 深链），覆盖总览 `/pay`、应用 `/pay/apps`、渠道
`/pay/channels`、订单 `/pay/orders`、对账中心 `/pay/reconciliation`、通知投递 `/pay/notifications`、
交易系统 `/pay/system` 七个页签。

#### Scenario: 从总览到渠道页

- **WHEN** 持有 `pay:read` 的账号在 `/pay` 总览点击「交易渠道」指标卡或子导航「渠道」
- **THEN** 跳转到 `/pay/channels` 渠道列表，子导航「渠道」为激活态

#### Scenario: 详情页激活所属页签

- **WHEN** 访问 `/pay/channels/{id}` 或 `/pay/orders/{id}`
- **THEN** 子导航对应「渠道」/「订单」页签为激活态，其余页签可继续跳转

#### Scenario: 子导航在双入口可用

- **WHEN** 分别从 hive 管理端（`hive.fde2e.com/pay`）与 accounts 用户端（`account.fde2e.com/pay`）打开交易模块
- **THEN** 两个入口均渲染同一子导航且链接为各自入口内的相对路径，不产生跨域死链

### Requirement: 交易总览指标卡可跳转

总览 `/pay` 的四张指标卡（交易应用、交易渠道、待支付订单、终止的通知投递）MUST 作为链接卡点击
跳转：应用 → `/pay/apps`、渠道 → `/pay/channels`、待支付订单 → `/pay/orders?status=UNPAID`、
终止通知 → `/pay/notifications?status=dead`，不得作为不可点卡片阻断导航。

#### Scenario: 点击指标卡到达列表

- **WHEN** 持有 `pay:read` 的账号在 `/pay` 点击「交易应用」「待支付订单」或「终止的通知投递」卡片
- **THEN** 分别跳转到对应列表页（待支付/终止通知带对应筛选参数）

### Requirement: 对账页签按能力显示

子导航「对账中心」页签 MUST 仅在调用者具备 `pay:reconcile` 或 `pay:admin` 时显示；无该能力账号
不可见该页签，直接访问 `/pay/reconciliation` 仍由页面权限态兜底。

#### Scenario: 无对账能力不显示对账页签

- **WHEN** 仅持 `pay:read` 的账号打开 `/pay` 或 `/pay/apps`
- **THEN** 子导航不出现「对账中心」；持 `pay:reconcile` 或 `pay:admin` 的账号可见并可跳到 `/pay/reconciliation`
