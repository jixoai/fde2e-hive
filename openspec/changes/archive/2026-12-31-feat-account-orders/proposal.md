# Proposal: feat-account-orders —— accounts 用户端「订单」页与导航（当前用户的订单；取消支付中订单 / 打开收银台完成扫码支付）

## Why

Owner 2026-12-31：「在 hive 中有『交易』这个大类，但是在 account 中，得有『订单』这个以及导航。区别在于交易是
订单+支付管理（支付渠道+商品管理）；而 account 的订单，特指当前这个用户的订单。支持『取消支付中订单』，和
『打开支付中的订单完成扫码支付』等动作」。

现状：accounts 用户端扁平一级导航（首页/我的应用/账号信息/登录与安全/关联的应用/我的组织）没有「订单」；
用户侧的充值订单（`chat_recharge_orders`，与 PAY `pay_orders` 一一映射）只能经 Chat 站点创建/查看，Hive 用户端
看不到自己的订单，也无法取消支付中订单或重新打开收银台链接；hive 管理端「交易」有全局/应用的订单、渠道与商品
管理（`/pay/orders`、`/pay/channels`、`pay_products`），它不是用户自己的订单视图。

## What Changes

1. **新增 capability `account-orders`**：用户订单页与导航 + 动作 + 后端接口。
   - 导航：accounts 扁平一级导航新增「订单」`/orders`（位于「首页」之后或「我的应用」相邻；所有人类账号可见）；
     `ROUTE_META_BY_ENTRY.accounts` 增 `/orders`（标题「订单」，分组「订单」）。
   - 页面 `apps/web/src/routes/accounts/orders-page.tsx`：消费级白话卡片/列表（桌面行卡 + 移动卡），只列当前
     登录用户自己的订单（按创建时间倒序，limit/offset 或加载更多），每单展示商品名/分类、状态中文标签
     （待支付/排队中/已支付/已取消/已过期）、金额（原价与应付/实付，尾数「幸运红包 −¥0.01」/「手续费 +¥0.01」）、
     创建时间/过期倒计时（可选）、动作按钮：
     - 支付中（pending）：主按钮「继续支付」/「打开收银台」（打开 `checkoutUrl` → `https://pay.fde2e.com/checkout/<token>`），
       次按钮「取消订单」（AlertDialog 确认；调用取消端点；成功刷新 + toast「订单已取消」）；
     - 排队中（queued）：仅「取消订单」+ 排队提示（若有 position/eta 字段可展示）；
     - 已支付/已取消/已过期：无动作，仅状态。
     - 五态齐备（加载骨架/空态引导/错误可重试/权限不足（未登录自动跳登录）/成功），SSE 或轮询实时刷新
       （hive 已有 `account:<id>` 事件 / 复用 `/api/chat/recharge/ws` 对 accounts 不可用 → 用户订单页采用 15s 轮询
       兜底 + 窗口 focus 刷新，或优先接入现有账户事件流；按最小实现：`useQuery` refetchInterval + 操作后 invalidate）。
   - 后端 `server/internal/httpapi/me_orders.go`（新 slice `me-orders`）：
     - `GET /api/me/orders?limit=&offset=`（accounts 会话、人类账号；仅返回 `chat_recharge_orders.account_id = 会话账号`
       的订单，倒序；投影商品、状态、金额、时间、`checkoutUrl`（pending 时由 `pay.CheckoutToken` 生成，queued 无）、
       `recycleAt`/`expiresAt`、`canCancel`/`canPay`；`no-store`；机器凭据 403 `E_FORBIDDEN` 或按 `/api/me/*` 口径；
       未登录 401）。
     - `POST /api/me/orders/{id}/cancel`（仅本人订单；queued → cancelled；pending → `CloseOrderImmediate` 关闭 PAY 订单
       并释放金额 + `ReleaseOrderSlotsImmediate`，再 `rechargeAfterRelease` 队列分配；非支付中 409 `E_CONFLICT`；
       未知/他人 404 `E_NOT_FOUND`；写审计 `me.order.cancelled`（meta: rechargeOrderId/productId/reason），
       成功后返回 `{ order }` 投影。实现复用 `recharge_queue.go`/`chat_recharge.go` 里的 `scanChatRechargeOrder` /
       `chatRechargeOrderDTO` / `cancelRechargeOrder` 逻辑（抽公共函数或用同一内部函数；需处理与在飞
       `feat-pay-products-recharge-queue` 分支的合并：该分支把 `chat_recharge_orders` 重建为 queued/pending/credited/
       cancelled/expired，并已有 `chatRechargeOrderDTO`、`chatRechargeOrderSelect`、`cancelRechargeOrder`、
       `chatActiveRechargeOrder` 等；本线需 rebase 到其合入后的 main 再接线）。
     - CLI 投影：`me-orders-*` 操作标 browser（理由：accounts 用户端会话自助面，CLI 用 `hive chat recharge`/无等价面）。
     - 审计：`audit.Summary` 加 `me.order.cancelled`（"取消订单"）；humanize labels；audit meta allowlist 复用
       `rechargeOrderId`/`productId`/`reason`/`status` 等已存在键（缺则补）。
     - OpenAPI 重新 emit（`go run ./cmd/hive spec emit`）+ `cd cli && go run . gen`。
   - `apps/web/src/lib/api.ts`：`MeOrder` 类型 + `api.myOrders(query)` / `api.cancelMyOrder(id)`；
     `lib/hooks.ts`：`queryKeys.myOrders` + `useMyOrders` / `useCancelMyOrder`（成功后 invalidate）。
   - `components/blocks/nav-items.ts`：`ACCOUNTS_NAV_GROUPS` 增「订单」条目（icon 用 lucide `ReceiptTextIcon`/优先已用过的图标
     家族）；`ROUTE_META_BY_ENTRY.accounts` 增 `/orders`；`router.tsx` accountsRoutes 增 `{ path: "orders", element: <AccountOrdersPage/> }`。
   - 订单来源：当前生产用户订单为 `chat_recharge_orders`（Chat 积分充值；PAY 订单由 Chat 站点下单入口创建）。
     （在飞 `feat-pay-products-recharge-queue` 会把它扩展为商品+队列模型，字段更多；本线读取时需兼容其字段并
     以合并后的 main 为准。）
2. **规格 delta**：
   - `account-orders`（ADDED，新 capability）：用户订单页与导航；支付中订单动作（取消与打开收银台）；用户订单后端接口。
   - `console-ux`（MODIFIED）：用户端扁平一级导航新增「订单」`/orders`（在「我的应用」前/相邻），双入口分流与「用户端导航不含控制台条目」场景同步包含「订单」。
   - `pay-platform`（MODIFIED）：收银台与订单状态补充「用户订单（归属账号的订单）由 `/api/me/orders` 只读本人并支持取消」。

## Capabilities

### Added Capabilities
- `account-orders`: 用户订单页与导航、支付中订单取消与打开收银台动作、`/api/me/orders` 与 `/api/me/orders/{id}/cancel`。

### Modified Capabilities
- `console-ux`: 用户端扁平一级导航增「订单」。
- `pay-platform`: 用户订单（按账号归属）的用户端只读/取消接口。

## Impact

- 后端：`server/internal/httpapi/me_orders.go`（新 slice）+ `cli_operations.go` + `apierr`/`audit`/`humanize`（按需）+ `server/api/openapi.json` + `cli/internal/cmd/operations_generated.go`；依赖 `recharge_queue.go`/`chat_recharge.go` 的既有函数（与在飞分支合并）。
- 前端：`apps/web/src/routes/accounts/orders-page.tsx`（新）、`routes/accounts/orders-page.test.tsx`、`lib/api.ts`、`lib/hooks.ts`、`components/blocks/nav-items.ts`、`router.tsx`、`ROUTE_META_BY_ENTRY`、测试 `accounts-pages.test.tsx`/`nav-items.test.ts`/`router.test.ts`、`lib/api.test.ts`。
- 设计：按 Owner 要求走 `fde2e-frontend-standards` + `design` skill（交互原型 HTML + README 存 `design/accounts-domains/accounts-portal/` 或在 `design/accounts-domains/orders/`；先评审视觉稿再实现页面）。
- 部署：随 Hive 常规 `deploy-go.sh`；无 nginx 变化（`/api/me/orders` 走既有 `/api/me/` 路由与 `isAccountsAudiencePath` 前缀 `/api/me/` 已覆盖）。

## Non-Goals

- 不做管理端「交易」的渠道/商品管理（属 `/pay/channels`、`/pay/products` 与在飞 change）。
- 不做用户订单详情页（v1 列表行卡内展示全部字段；后续可加 `/orders/{id}`）。
- 不做退款/申诉/发票/历史归档；不新增用户端创建订单入口（下单仍在 Chat/产品站点冒泡）。
- 不重建已删除的 P2P `trade_orders`；用户订单只来自现有 `chat_recharge_orders`/PAY 订单模型。
