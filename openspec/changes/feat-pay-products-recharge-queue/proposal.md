# Proposal: feat-pay-products-recharge-queue

## Why

Owner 2026-12-31 提出四点（前两点已在上一批 PAY/Chat 充值里部分落地，本轮统一改口径）：

1. 支付尾数不要 `+0.01`，而是 `-0.01` 并解释为「幸运红包」；商品价格附近允许
   `price-0.10..price+0.10`（更少＝幸运红包，更多＝手续费），优先分配负数尾数。
2. 「充值」订单：去支付创建一个充值订单并把一个金额（如 ¥9.98）锁定给该用户，
   一个用户同时最多一个「充值中」订单；窗口 2–5 分钟（>2 分钟可被回收二维码，
   >5 分钟失效并码失效）；二维码页/订单列表提供「取消订单」；重复充值时若已有
   充值中订单，提示用户选择「取消旧单并新建」或「继续旧单」。
3. 后台「上架商品」：商品含名称/分类/描述/缩略图/价格/（Chat）积分，商品不存二维码池
   字段；商品二维码池由统一渠道「按金额收款码」（`amountQrCodes`）按金额区间
   `[price-10, price+10]` 动态过滤得到，仅用于展示池内可用码数；商品无二维码池时前端
   回退为手输金额。
4. 排队与实时推送：金额池全部锁单耗尽触发「收银正忙，预计 HH:MM 之前给您分配订单」；
   队首且最早支付中订单 2 分钟回收点 ≤5 秒时显示「请稍等，预计 N 秒内给您分配订单」并
   在合适时间推送二维码；提供 WebSocket 把排队状态整理为状态机并推送，服务端秒级调度
   负责 2 分钟回收（最早支付中订单）、5 分钟失效与队首分配。
5. 正常界面保持精简：说明文字只允许 Modal 或 tooltip（UI 设计圣杯），清理 `/apps/chat`
   存量说明文案、帮助 Modal 的 Sparkles 图标与 Chat 账号弹窗套弹窗。

## What Changes

### pay-kit v0.2.0（破坏性小版本，public repo）
- `amount`：尾数改为有符号偏移 `-10..+10`（扫描顺序 `-1,-2,…, -10, 0, +1,…, +10`），
  `MinTailSlot=-10`、`MaxTailSlot=10`、`MaxPayableCents = MaxCents+10`；`Slot.Validate`
  接受 `-10..10`；`Allocation.PayableCents = BaseCents + Slot`。
- `webhook.ParseEvent`：金额边界改为 `requested>=1`、`payable>=1`、`received>=0`
  （去掉 `payable >= requested`，否则幸运红包单验签后 422）。
- CHANGELOG 0.2.0 + docs/CONTRACT.md 更新；tag `v0.2.0`；Hive `go.mod` 升级到 `v0.2.0`。

### Hive PAY 核心
- 迁移 `0056_pay_products_recharge_queue.sql`（0055 已被在飞零存储分支占用）：
  - `pay_orders` 金额 CHECK：`payable_cents BETWEEN 1 AND 9999999999`；
    `pay_payment_slots` 金额 CHECK 扩为 `1..9999999999`。
  - 新表 `pay_products`（app_id/category/name/description/thumbnail_url/price_cents/
    credits_cents 可空/status listed|unlisted/sort_order/时间戳）。
  - 重建 `chat_recharge_orders`：关联 `product_id`（快照 product_name/category/credits_cents）、
    状态 `queued|pending|credited|cancelled|expired`、`pay_order_id` 可空、`payable_cents`
    可空、`activated_at`/`expires_at`/`closed_reason`/`cancelled_at`；部分唯一索引
    `(account_id) WHERE status IN ('queued','pending')`。
    Up 把生产 `chat.recharge_config.packs` 转成 `pay_products`（category `chat-points`，
    app_id=payAppId）并从配置 JSON 移除 packs；旧 3 条 pending 充值单无已入账数据，直接清空
    （Alpha 零兼容）。
- `pay` 包：有符号尾数槽位分配（`requested-10..requested+10`）；`CreateOrder` 支持
  `ExactPayableCents`（显式渠道 + 精确应付金额，槽位已占/冷却中返回 `pay_slots_exhausted`）；
  `CloseOrderImmediate`（关闭并立即释放槽位、冷却归零，用于充值取消/回收/过期）；
  `ChannelAmountQRCodes(channelID)` 导出渠道按金额收款码表；收银台页按尾数方向显示
  「幸运红包 −¥0.01」/「手续费 +¥0.01」；过期/关闭/争议时二维码打码（模糊 + 覆盖层）。
- 商品管理 API（PAY 控制面，pay:read/operate + 应用角色）：
  `GET/POST /api/pay/products`、`GET/PUT/DELETE /api/pay/products/{id}`；DTO 含动态
  `qrPoolCount`（该商品价格区间内渠道已配置的按金额收款码数）与 `qrPoolAvailable`
  （当前未被锁定数）；写审计 `pay.product.created/updated/deleted`；CLI 投影
  `hive pay products list|get|create|update|delete`。
- PAY 帮助 Modal/渠道页/订单 DTO 文案改为幸运红包口径；`SparklesIcon` 换成含义图标。

### Chat 充值（商品 + 充值订单 + 队列 + WS）
- 充值配置简化：`GET/PUT /api/apps/chat/recharge-config` 只保留 `{enabled, payAppId}`；
  `GET /api/chat/config` 的 `config.recharge` 为 `{enabled}`；CLI `hive chat recharge get|set`
  同步（去掉 packs）。
- `GET /api/chat/products/categories`、`GET /api/chat/products?category=&limit=&offset=`
  （chat Bearer，category 必填，分页，仅列当前收款应用的 listed 商品），返回
  `{id,category,name,description,thumbnailUrl,priceCents,creditsCents,minPayableCents,
  maxPayableCents,qrPoolCount,qrPoolAvailable}`。
- `POST /api/chat/recharge/orders {productId, amountCents?, idempotencyKey?, replace?}`：
  - 已有充值中（queued/pending）订单：同幂等键重放返回原单 200；`replace:true` 先取消旧单
    再新建；否则 409 `E_CONFLICT` 且 `details` 带 `activeOrder` 摘要供前端弹窗选择。
  - 二维码池模式：候选金额 = 商品绑定启用渠道的 `amountQrCodes` 落在 `[price-10,price+10]`
    的金额，按 `-1..-10,0,+1..+10` 顺序找空闲（无活跃槽位且不在冷却）→ 精确金额创建 PAY
    订单（5 分钟有效期，`recycle_at = activated_at + 2 分钟`），返回 `pending` + `checkoutUrl`；
    全部候选被锁 → 创建 `queued` 订单（无 PAY 订单）等待队列。
  - 二维码池为空：需 `amountCents`（限 `[price-10,price+10]`）；缺省 400 且 `details`
    带 `manualAmountRequired/minPayableCents/maxPayableCents`；金额被占用 409。
- `GET /api/chat/recharge/orders/current`、`GET /api/chat/recharge/orders?limit=`
  （当前充值中订单 / 最近订单列表）；`POST /api/chat/recharge/orders/{id}/cancel`
  （queued 直接取消；pending 关闭 PAY 订单并立即释放金额；credited 409）。
- 队列与调度：秒级 sweeper（生产 1s，`HIVE_RECHARGE_SWEEP_INTERVAL_MS` 可配）：
  - `pending` 超 5 分钟 → `expired`（关闭 PAY 订单、二维码打码）；超 2 分钟且存在排队订单
    （或队列需要）→ 回收：`cancelled(reason=recycled)` + 立即释放金额，再按队列顺序给队首
    分配可用金额并创建 PAY 订单、置 `pending`。
  - 取消/入账/过期释放金额后立即尝试给队列头部分配。
  - 每次状态变化通过 WS 推送。
- `GET /api/chat/recharge/ws`（raw chi 路由，先 `hello` Bearer 帧鉴权，再 `subscribe`
  `{productId}`）：推送 `recharge.state`，`phase` ∈ `available | manual_amount | pool_busy |
  queued | queue_head_soon | order_active`，含 `order`、`etaAt`、`etaSeconds`、
  `qrPoolAvailable`；`queued`/`pool_busy` 时 `etaAt` = 队首顺序对应最早 2 分钟回收点（或
  5 分钟过期点），`queue_head_soon` = 队首且回收点 ≤5 秒（`etaSeconds=1..5`）。
- 回调入账：`POST /api/chat/recharge/pay-webhook` 金额校验改为
  `requested == price`、`payable ∈ [price-10,price+10]`、`received >= payable`；入账后推 WS。
- 账号域/hive 域 nginx 增 `location = /api/chat/recharge/ws`（WS Upgrade + 3600s）。
- Chat 客户端（fde2e-chat-client）：「充值积分」改为账号弹窗内视图切换（不再嵌套 Modal）：
  分类筛选 → 商品列表（名称/缩略图/描述/价格/积分，分页加载，一次一个分类）→ 去支付：
  有充值中订单弹提示（取消旧单并新建 / 继续原订单）；展示充值中订单（金额、二维码/收银台
  链接、倒计时 2 分钟回收/5 分钟失效、取消订单按钮）与最近订单列表；二维码池耗尽/排队时
  显示 WS 推送的倒计时文案「收银正忙，预计 HH:MM 之前给您分配订单」或「请稍等，预计 N 秒内
  给您分配订单」并在分配后自动展示二维码；无二维码池商品显示金额输入（范围 price±0.10）。

## Known limitations / 残余风险

- 静态个人收款码按金额对账：2 分钟回收复用同一金额后，旧用户若在关闭后仍付该金额，流水
  会按金额命中新活跃订单（不可区分）。缓解：旧单关闭后收银台页立即显示已关闭且二维码打码；
  队列优先分配其它空闲金额（仅完善 UI 呈现，不改变匹配算法）。
- 现有 `amountQrCodes` 上限 1000 条；商品区间候选最多 21 个金额。

## Impact

- pay-kit：`amount/amount.go`、`webhook/webhook.go`、测试、CHANGELOG、CONTRACT。
- Hive 后端：`server/db/migrations/0056_*.sql`、`internal/pay/{slots,orders,channels,exports,reconcile}.go`、
  `internal/paygateway/checkout.go`、`internal/httpapi/{chat_recharge.go,chat_products.go,recharge_queue.go,recharge_ws.go,pay.go,cli_operations.go,audit*.go}`、
  `internal/audit/audit.go`、`server/cmd/hive/{main.go,serve_pay.go}`、`server/api/openapi.json`、CLI `hive pay products`/`chat recharge`。
- Hive Web：`apps/web/src/routes/pay/{products-page.tsx,pay-app.tsx,pay-nav.tsx,pay-help-dialog.tsx,pay-hooks.ts}`、
  `apps/web/src/routes/apps/{chat-app.tsx,chat/chat-recharge-card.tsx}`、`apps/web/src/components/blocks/nav-items.ts`、`src/lib/pay-api.ts`。
- 部署：`deploy/hive/nginx/{account,hive}.fde2e.com.conf` + `nginx-config.test.mjs`。
- Chat 客户端：`src/components/auth/HiveAccountDialog.tsx`、`src/services/{hive.ts,config.ts,recharge*.ts}`、
  `src/i18n/{zh,en}.ts`、`scripts/trade-ui-probe.mjs`、新增 `scripts/recharge-probe.mjs`。
