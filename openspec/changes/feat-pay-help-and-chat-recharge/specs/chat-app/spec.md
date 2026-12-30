# chat-app Specification Delta

## ADDED Requirements

### Requirement: Chat 积分充值配置与下单

Hive SHALL 提供仅管理员可调的 `GET/PUT /api/apps/chat/recharge-config` 保存充值配置（`enabled`、
`payAppId`、积分包 `{id,title,creditsCents,priceCents}`）；启用时 MUST 校验收款交易应用 active、
通知回调域与 Hive 同主机、回跳域已配置、已绑定启用渠道、积分包合法且 ≥1，写审计
`chat.recharge.config.update`。`GET /api/chat/config` MUST 在 `config.recharge` 下发 `{enabled, packs}`。
登录用户 SHALL 可 `POST /api/chat/recharge/orders`（chat Bearer，`{packId, idempotencyKey?}`）创建
PAY 订单并返回 `checkoutUrl`；同账号同幂等键重复提交 MUST 幂等返回同一订单。CLI 投影 MUST 暴露
`hive chat recharge get|set`。

#### Scenario: 配置校验与启用

- **GIVEN** 管理员登录并已创建 active 的收款交易应用（回调域 `https://hive.fde2e.com`、回跳域 `https://chat.fde2e.com`、绑定启用渠道）
- **WHEN** 管理员 PUT 启用配置 + 积分包
- **THEN** 200 保存成功并写 `chat.recharge.config.update` 审计；应用缺回调域/回跳域/渠道绑定或为 paused 时返回 400 `E_VALIDATION` 并带字段定位

#### Scenario: 用户下单与幂等

- **GIVEN** Chat 积分充值已启用，积分包 `p100`（100 积分 / 1000 分）
- **WHEN** 登录用户 `POST /api/chat/recharge/orders {packId:"p100", idempotencyKey:"k1"}` 两次
- **THEN** 首次 201 返回充值订单与 `https://pay.fde2e.com/checkout/<token>` 链接（PAY 订单 `notify_url=https://hive.fde2e.com/api/chat/recharge/pay-webhook`、`return_url=https://chat.fde2e.com/?recharge=return`、原价 1000 分）；重复提交 200 返回同一订单且不再创建 PAY 订单

#### Scenario: 未启用与未知积分包

- **WHEN** 充值未启用时下单，或 `packId` 不存在
- **THEN** 分别返回 503 `E_APP_NOT_CONFIGURED` 与 400 `E_VALIDATION`

### Requirement: Chat 积分充值 PAY 回调入账

Hive SHALL 提供匿名端点 `POST /api/chat/recharge/pay-webhook`（公共路径），以原始请求体做
`perpay:webhook:v1` 验签（±5 分钟窗）；验签失败 401 不入账。`PAYMENT_CONFIRMED` MUST 校验订单归属
签名应用、商户单号、`CONFIRMED` 状态与实收 ≥ 原价，不符 404（跨应用归属）/409/422 不入账；未知订单返回 503 可重试（不永久终止投递）。通过后在同一事务内
提高 Magpie 上限并置 on、更新 `balance_cents`、写 `points_ledger(reason='recharge')`、置充值订单
`credited`、写审计与 `account:<id>` 事件；同一订单只入账一次（重复回调幂等 ACK 不再入账）。成功返回
HTTP 200 与 4 字段 ACK（`perpay:webhook-ack:v1`）。`PAYMENT_DISPUTED` 仅记审计并 ACK。

#### Scenario: 有效回调入账一次

- **GIVEN** 用户充值订单 `p100` 对应的 PAY 订单已通过对账确认 `CONFIRMED`，PAY 产生 `PAYMENT_CONFIRMED` 事件
- **WHEN** 以应用签名密钥对原始 body 正确签名并 POST 回调
- **THEN** 返回 200 与匹配 `event_id`/`delivery_id` 的 4 字段 ACK；用户 `balance_cents` 增加 100，Magpie total cost 上限提高 1.00 且 Key 置 on，写一条 `points_ledger(reason='recharge', ref_id=充值订单 id)`、`chat.recharge.credited` 审计与 `account:<id>` 事件，充值订单 `status='credited'`；再次重放同一回调返回 200 ACK 且不重复入账

#### Scenario: 验签与金额负例不入账

- **WHEN** 回调使用错误密钥/未知 key_id 签名，或事件金额/商户单号/PAY 订单状态不符
- **THEN** 分别返回 401/404（跨应用）/409/422，不入账、不写充值流水；错误密钥与未知 key_id 均返回 401；未知订单返回 503 可重试
