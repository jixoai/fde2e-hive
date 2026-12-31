# chat-app Specification Delta

## MODIFIED Requirements

### Requirement: Chat 积分充值配置与下单

Hive SHALL 提供仅管理员可调的 `GET/PUT /api/apps/chat/recharge-config`（`enabled` 与 `payAppId`；
启用时校验收款交易应用 active、通知回调域与 Hive 同主机、回跳域、启用渠道绑定，写审计
`chat.recharge.config.update`）；`GET /api/chat/config` MUST 在 `config.recharge` 下发 `{enabled}`。
积分包由「上架商品」（`pay_products`，category `chat-points`）取代。登录用户 SHALL 可
`GET /api/chat/products/categories`、`GET /api/chat/products?category=&limit=&offset=`（category 必填，分页）
并 `POST /api/chat/recharge/orders` 创建充值订单。CLI 投影 MUST 暴露 `hive chat recharge get|set`（不含 packs）。

#### Scenario: 配置校验与启用

- **GIVEN** 管理员已创建 active 收款交易应用（回调域 `https://hive.fde2e.com`、回跳域 `https://chat.fde2e.com`、绑定启用渠道）
- **WHEN** 管理员 PUT `{enabled:true, payAppId}`
- **THEN** 200 保存并写审计；应用缺回调域/回跳域/渠道绑定或为 paused 返回 400 `E_VALIDATION` 带字段定位

#### Scenario: 用户下单与幂等

- **GIVEN** Chat 积分充值已启用，商品 `p100`（100 积分 / 1000 分，已上架）
- **WHEN** 登录用户 `POST /api/chat/recharge/orders {productId:"p100", idempotencyKey:"k1"}` 两次
- **THEN** 首次 201 返回充值订单（pending 或 queued）与 `https://pay.fde2e.com/checkout/<token>` 链接（PAY 订单 `notify_url=https://hive.fde2e.com/api/chat/recharge/pay-webhook`、`return_url=https://chat.fde2e.com/?recharge=return`、原价 1000 分）；重复提交 200 返回同一订单且不再创建 PAY 订单

#### Scenario: 未启用与未知积分包

- **WHEN** 充值未启用时下单/列商品，或 `productId` 不存在 / `category` 缺失
- **THEN** 分别返回 503 `E_APP_NOT_CONFIGURED` 与 422 `E_VALIDATION`（`category` 缺失由 huma required query 校验返回 422；商品不存在为 404 `E_NOT_FOUND`）

#### Scenario: 商品列表按分类分页

- **WHEN** 登录用户 `GET /api/chat/products?category=chat-points&limit=10`
- **THEN** 只返回该分类 listed 商品（名称/缩略图/描述/价格/可选积分/`qrPoolCount`/`qrPoolAvailable`）；分类列表返回当前收款应用全部 listed 分类

#### Scenario: 充值订单锁与替换

- **GIVEN** 登录用户已有充值中（pending/queued）订单
- **WHEN** 再次 `POST /api/chat/recharge/orders {productId}` 未带 `replace`，或带 `replace:true`
- **THEN** 前者 409 `E_CONFLICT` 且 `details.activeOrder` 含原订单摘要；后者先取消旧单（释放金额）再新建 201

### Requirement: Chat 积分充值 PAY 回调入账

Hive SHALL 提供匿名端点 `POST /api/chat/recharge/pay-webhook`，以原始请求体做 `perpay:webhook:v1` 验签；
`PAYMENT_CONFIRMED` MUST 校验订单归属应用、商户单号、`CONFIRMED` 状态与金额
（`requested == 商品价格`、`payable ∈ [price-10, price+10]`、`received >= payable`），不符 404（跨应用）/409/422
且不入账；未知订单 503 可重试。通过后在同一事务内提高 Magpie 上限并置 on、更新 `balance_cents`、
`points_ledger(reason='recharge')`、置充值订单 `credited`、写审计与 `account:<id>` 事件；同一订单只入账一次；
成功返回 200 与 4 字段 ACK；`PAYMENT_DISPUTED` 仅记审计并 ACK。

#### Scenario: 有效回调入账一次

- **GIVEN** 充值订单对应 PAY 订单已确认 `CONFIRMED` 且产生 `PAYMENT_CONFIRMED` 事件
- **WHEN** 以应用签名密钥对原始 body 正确签名并 POST 回调
- **THEN** 返回 200 与匹配 `event_id`/`delivery_id` 的 4 字段 ACK；用户 `balance_cents` 增加商品积分，Magpie total cost
  上限提高、Key 置 on，写 `points_ledger(reason='recharge', ref_id=充值订单 id)`、`chat.recharge.credited` 审计与
  `account:<id>` 事件，充值订单 `status='credited'`；重放同一回调返回 200 ACK 且不重复入账

#### Scenario: 验签与金额负例不入账

- **WHEN** 回调签名错误/未知 key_id，或事件金额/商户单号/PAY 订单状态不符
- **THEN** 分别返回 401/404（跨应用）/409/422，不入账、不写充值流水；未知订单返回 503 可重试

## ADDED Requirements

### Requirement: Chat 充值订单状态机与调度

Hive SHALL 为充值订单提供状态机 `queued → pending → credited|cancelled|expired`，每账号最多一个充值中
（queued/pending）订单（部分唯一索引兜底）。`pending` 有效期 5 分钟（`expires_at`），`activated_at + 2 分钟`
为可回收点；取消与过期 MUST 关闭 PAY 订单并立即释放金额。`GET /api/chat/recharge/orders/current`、
`GET /api/chat/recharge/orders` 与 `POST /api/chat/recharge/orders/{id}/cancel` SHALL 提供查询与取消。

#### Scenario: 取消与过期

- **WHEN** 用户调用取消 `pending` 或 `queued` 订单，或 `pending` 到达 `expires_at` 无付款
- **THEN** `queued` 直接 `cancelled`；`pending` 关闭 PAY 订单并立即释放金额（冷却归零）；到期置 `expired` 并释放；
  `credited` 订单取消返回 409

### Requirement: 充值队列调度与回收重分配

服务端秒级 sweeper MUST：最早 `pending` 超过 2 分钟且存在 `queued` 订单时回收（`cancelled(reason=recycled)` + 关闭
PAY 订单 + 释放）；每次释放后按 `created_at` 顺序为队列头在可用候选金额上创建 PAY 订单并置 `pending`；候选金额
= 商品绑定启用渠道 `amountQrCodes` 的 `[price-10, price+10]` 中无活跃占用且不在冷却者，按 `-1..-10,0,+1..+10`
顺序选择；候选全部被锁则保持 `queued`。

#### Scenario: 回收重分配

- **WHEN** 商品池仅一个候选金额被用户 A 的 `pending` 订单占用，用户 B 下单得到 201 `status=queued`，到达 A 的 `activated_at+2分钟`
- **THEN** A 置 `cancelled` 且 PAY 订单关闭、金额释放；B 在同一轮获分配并置 `pending` 且返回/推送 `checkoutUrl`

#### Scenario: 已付款释放后分配

- **WHEN** 占用金额的 A 订单被确认入账（`credited`）释放金额而队列非空
- **THEN** 释放后队列头立即获分配（释放优先于 2 分钟回收）

### Requirement: 充值 WebSocket 状态推送

Hive SHALL 提供 `GET /api/chat/recharge/ws`（raw 路由）：首帧 `hello {token}` 以 chat Bearer 校验（失败关闭 4401），
`subscribe {productId}` 后 MUST 推送 `recharge.state`：`phase` ∈ `available|manual_amount|pool_busy|queued|queue_head_soon|order_active`，
含 `order`、`etaAt`、`etaSeconds`、`qrPoolAvailable`、`position`；下单、取消、回收、过期、入账与调度变化时 MUST 再次推送。

#### Scenario: 队首 5 秒临期提示

- **WHEN** 当前用户是队列头且对应最早回收/过期点距现在 ≤5 秒
- **THEN** `phase=queue_head_soon` 且 `etaSeconds=1..5`；非队首等待为 `pool_busy`/`queued`（`etaAt` 为最早可用时刻）；
  分配后推送 `order_active` 与 `checkoutUrl`

#### Scenario: 无效令牌

- **WHEN** `hello` 令牌无效或缺少 `hello`
- **THEN** 连接以 4401 关闭且不推送任何状态

### Requirement: 充值手动金额回退

商品在绑定渠道无任何区间内按金额收款码（池为空）时，下单 MUST 要求显式 `amountCents`（`[price-10, price+10]`）；
缺省 400 且 `details` 带 `minPayableCents`/`maxPayableCents`；金额被占用或冷却时 409 或进入 `queued`；
WS 推送 `phase=manual_amount`。

#### Scenario: 池空手输金额

- **WHEN** 商品无二维码池且用户 `POST /api/chat/recharge/orders {productId}` 无 `amountCents`
- **THEN** 返回 400 且 `details` 含 `minPayableCents=990`、`maxPayableCents=1010`；带合法 `amountCents` 后创建精确金额 PAY 订单

### Requirement: Chat 充值客户端非嵌套界面

chat.fde2e.com 账号弹窗的「充值积分」MUST 以视图切换（不套第二层 Modal）展示：分类筛选、按分类分页加载的商品
列表（名称/缩略图/描述/价格/到账积分）、去支付、充值中订单（金额/二维码或收银台链接/倒计时/取消订单）、最近订单
列表；存在充值中订单时再次去支付 MUST 弹出提示让用户选择「取消旧单并新建」或「继续原订单」；队列时 MUST 显示由
WS 推送的倒计时文案并在分配后自动展示二维码；无池商品回退金额输入。

#### Scenario: 重复充值提示

- **GIVEN** 用户已有充值中订单
- **WHEN** 用户点击某商品「去支付」
- **THEN** 不直接跳收银台，弹出提示选择「取消旧单并新建」（`replace:true`）或「继续原订单」

#### Scenario: 队列倒计时与自动推送

- **WHEN** 下单返回 `queued` 或 WS 推送 `pool_busy`/`queue_head_soon`
- **THEN** 显示「收银正忙，预计 HH:MM 之前给您分配订单」或「请稍等，预计 N 秒内给您分配订单」；推送 `order_active` 后自动展示订单与二维码
