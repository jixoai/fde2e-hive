# Proposal: fix-hive-pay-nav

## Why

Owner 2026-12-30 在 Hive 管理端点开 `/pay` 后找不到交易渠道入口：左侧导航只有「交易」一项（指向
`/pay` 总览），总览页的「交易渠道」只是不可点击的统计卡，整个交易模块的九个子屏（应用/渠道/订单/
对账中心/通知投递/交易系统）没有任何页内导航；除手输 URL 外无法到达 `/pay/channels`，渠道刚创建后
Owner 因此找不到配置页。

## What Changes

1. `PayApp` 容器顶部新增交易模块子导航（line Tabs + NavLink 深链）：总览 `/pay`、应用 `/pay/apps`、
   渠道 `/pay/channels`、订单 `/pay/orders`、对账中心 `/pay/reconciliation`、通知投递
   `/pay/notifications`、交易系统 `/pay/system`；详情页（`apps/:id`、`channels/:id`、`orders/:id`）
   保持所属页签激活；对账中心页签仅对 `pay:admin` 或 `pay:reconcile`+`pay:operate` 可见（与服务端口径一致）。
2. 总览 `/pay` 的四张指标卡改为可点击链接卡：交易应用 → `/pay/apps`、交易渠道 → `/pay/channels`、
   待支付订单 → `/pay/orders?status=UNPAID`、终止的通知投递 → `/pay/notifications?status=dead`。
3. 测试：新增 `pay-nav.test.tsx` 锁定子导航链接与激活态、对账页签能力门、总览卡跳转；既有交易页测试
   回归。
4. OpenSpec：`pay-platform` spec 新增 3 个 Requirements（交易模块子导航与入口 / 交易总览指标卡可跳转 / 对账页签按能力显示）。

## Impact

- 前端：`apps/web/src/routes/pay/pay-app.tsx`、`apps/web/src/routes/pay/overview-page.tsx`、
  新增 `apps/web/src/routes/pay/pay-nav.tsx`（或内联在容器）、测试。
- 后端/数据：无改动。
