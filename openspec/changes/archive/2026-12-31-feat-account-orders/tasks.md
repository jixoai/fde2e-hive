# Tasks: feat-account-orders

## S. 规格

- [x] S1 proposal + specs（account-orders ADDED；console-ux / pay-platform MODIFIED）；`openspec validate feat-account-orders --strict --json` valid 0 issues

## D. 设计（design skill + fde2e-frontend-standards）

- [x] D1 用 design skill 产出 `/orders` 用户订单页交互原型（自包含 HTML，`<html data-zcode-design>`，深/浅色 + 1440/390 两视口 + 五态 + 空态 + 取消确认对话框 + 支付中卡片含「继续支付」「取消订单」），放 `design/accounts-domains/orders/`（`orders.html` + `README.md` + `screens/` 截图），风格沿用 `design/accounts-domains/accounts-portal` 的令牌/版式与消费级白话；按 `fde2e-frontend-standards`（shadcn 官方件语义、无说明文字、删除测试、lucide 单色）；读图审查用 vision 子代理；评审通过后进入实现

## B. 后端：用户订单接口（依赖在飞 feat-pay-products-recharge-queue 的模型）

- [x] B1 `server/internal/httpapi/me_orders.go`（slice `me-orders`）：
  - `GET /api/me/orders?limit=&offset=`（accounts 受众人类会话；仅 `chat_recharge_orders.account_id = snap.AccountID`；按 created_at DESC；返回 `{items, total, limit, offset}`；每项投影 `id, productId, productName, productCategory, creditsCents, priceCents, requestedCents?, payableCents?, tailCents?, status, activatedAt?, recycleAt?, expiresAt?, createdAt, cancelledAt?, closedReason?, creditedAt?, checkoutUrl?（仅 pending 由 CheckoutToken 生成；queued/已关闭不生成）, canCancel（queued|pending）, canPay（pending 且有 checkoutUrl）`；`no-store`；limit 默认 20 最大 50）
  - `POST /api/me/orders/{id}/cancel`（仅本人订单；queued → cancelled；pending → `CloseOrderImmediate` + `ReleaseOrderSlotsImmediate` + `rechargeAfterRelease`；非 queued/pending 409 `E_CONFLICT`；他人/未知 404；审计 `me.order.cancelled` meta `{rechargeOrderId, productId, status, reason}`）
  - 机器凭据 403 `E_FORBIDDEN`（或按 accounts human 自助面口径，参考 `requireAccountsHuman` 的 machine 分支）；未登录 401；mustChange 门由全局 mustChangeGate 拦截
  - 复用 `chatRechargeOrderSelect`/`scanChatRechargeOrder`/`chatRechargeOrderDTO`/`cancelRechargeOrder` 的公共逻辑；若在飞分支尚未合入 main，需先 rebase 集成，或在本线以可合并方式抽取 helper（与评审确认合并顺序）
  - `cli_operations.go`：`me-orders-list`/`me-order-cancel` browser + 理由；`audit.Summary` 加 `me.order.cancelled` → "取消订单"；`humanize` 标签（如 status 标签若走 humanize）；audit allowlist 补缺键；`go run ./cmd/hive spec emit` + `cd cli && go run . gen`；`go vet`/`gofmt`；`TEST_DATABASE_URL=… go test ./internal/httpapi -run 'TestMeOrders'`（新库）
- [x] B2 Go 测试 `me_orders_test.go`：本人列表只含本人（他人订单不出现）；未登录 401；机器 token 403；取消 pending → status=cancelled + PAY 订单 CLOSED + 槽位释放 + 审计落库；取消 queued 直接 cancelled；取消 credited/已取消 409；取消他人/不存在 404；`checkoutUrl` 仅 pending 出现且是 `https://pay.fde2e.com/checkout/<43 字符>`；limit/offset；

## W. 前端：订单页 + 导航 + hooks

- [x] W1 `lib/api.ts`：`MeOrder` 类型 + `api.myOrders({limit?,offset?})` + `api.cancelMyOrder(id)`；`lib/hooks.ts`：`queryKeys.myOrders`、`useMyOrders`（refetchInterval 15s 兜底 + staleTime）、`useCancelMyOrder`（成功 invalidate + toast）；`lib/api.test.ts` 用例（路径/方法/错误映射）
- [x] W2 `components/blocks/nav-items.ts`：`ACCOUNTS_NAV_GROUPS` 插入「订单」`/orders`（图标 lucide `ReceiptTextIcon`/`ShoppingBagIcon` 等已用家族；关键词 订单 orders）；`ROUTE_META_BY_ENTRY.accounts` 增 `/orders: {title:"订单", group:"订单"}`；`router.tsx` accountsRoutes 增 `{ path: "orders", element: <AccountOrdersPage/> }`（lazy 或直接 import）；`lib/entry`/`router.test`/`nav-items.test` 更新
- [x] W3 `routes/accounts/orders-page.test.tsx` 与组件 `routes/accounts/orders-page.tsx`：按设计稿实现：
  - PageHeader「订单」（0-1 主按钮原则：无主按钮）；加载骨架、空态（引导去首页/我的应用）、错误可重试、成功列表；移动卡/桌面布局、触控 ≥44px、无横溢；
  - 状态中文标签（待支付/排队中/已支付/已取消/已过期）、金额 + 幸运红包/手续费尾数文案、时间；
  - pending 卡片：「继续支付」外链 `checkoutUrl`（`target=_blank rel=noopener`）+「取消订单」；queued：「取消订单」；已支付/已取消/已过期无按钮；
  - 取消确认 AlertDialog（标题「取消订单？」+ 说明 + 确认「取消订单」/取消「再想想」，pending 时 loading 禁用），成功后 toast「订单已取消」+ invalidate；
  - 取消失败（409 等）可读错误（toast/Alert），不丢列表；
  - 测试：空态/列表/取消调用路径/成功后刷新/失败错误/按钮显隐/检查 URL `checkoutUrl`/移动视口/无 term 泄漏（无 pay:read 等）
- [x] W4 设计视觉验收（vision 子代理读设计稿与实现截图）；若 Owner 视觉要求：按 `fde2e-frontend-standards` 官方件/令牌；`pnpm --filter @fde2e-hive/web test`、typecheck、build、`pnpm exec vp lint --ignore-pattern 'attic/**'`（0 新诊断）、`pnpm audit:contrast`、`git diff --check`

## V. 复核与收尾

- [x] V1 独立子代理复核（安全红队：只读本人、取消越权 404、机器凭据拦住、审计无凭据；功能链路：列表/取消/打开收银台/刷新；视觉：1440/390 深/浅截图），P0/P1 清零
- [x] V2 归档、PR 合并、部署、线上验收（真实账号下单 → /orders 看订单 → 取消 → 收银台链接可用；截图/报告）、fde2e 指针

## 归档记录（2026-12-31）

- 实现：PR #52 merge commit `60761a2d`（`/api/me/orders`、`/orders` 页与导航、设计原型 `design/accounts-domains/orders/`）。
- 独立复核（agent_cea5aa5e，HEAD `0f81d3b7`）：**NO-MERGE**（P0=0；P1×3，P2×7）——P1-1 OpenSpec delta 基于旧基线（pay-platform MODIFIED 丢 main 5 场景中 2 个、回退旧尾数口径；console-ux requirement >500 触发 strict WARNING）；P1-2/P1-3 设计原型 vision P1（390 抽屉叠印、表格金额列头对齐）已在 `design/agent-token-login` 分支 `72a76d50` 修复。
- fix-forward（本批）：pay-platform delta 以 main 现行 requirement 正文 + 5 场景重写仅追加用户订单句；console-ux delta requirement 压缩至 ≤500 字（场景文本保留）；tasks P2（勾选、组件名 `AccountOrdersPage`、EOF 空行）；`design/accounts-domains/orders/` 带入 `72a76d50`+`524e4158` 修复；`openspec validate feat-account-orders --type change --strict --json` 0 issue → 归档。
- P1-2/P1-3 设计修复随 `design/accounts-domains/orders/`（orders.html + 8 张 screens + README）进入 main；agent-token-login 设计文件（741f9988/d53a5b1d）保留在 E 线分支。
