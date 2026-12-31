# pay-platform Specification (delta: feat-account-orders)

## MODIFIED Requirements

### Requirement: 收银台与订单状态

系统 SHALL 为每笔订单生成唯一应付金额（原价加 `0.01..0.99` 尾数，受渠道槽位与冷却约束）并提供
收银台展示与轮询状态；订单 SHALL 支持幂等键与商户单号去重、关闭、过期；用户订单（`chat_recharge_orders` 等归属于账号的订单）SHALL 由用户端 `/api/me/orders` 只读本人订单并支持取消（见 account-orders）；金额字段 MUST 区分下单金额、
应付金额与实收金额；收银台 token MUST 为 32 字节 base64url 高熵随机、不携带 PII、按 IP 限流，
订单表 SHALL 保存 `checkout_token_hash`（唯一）以按 token 查单，并以密文列保存 token 本身供幂等重放/查询复用；
幂等重放与易支付重复查询 MUST 返回同一 `checkout_url`（不得轮换 token 而使买家已打开的收银台链接失效）。

#### Scenario: 尾数防冲突

- **WHEN** 同一渠道在同一时刻存在多个待付订单
- **THEN** 每个订单的应付金额尾数互不相同；槽位耗尽时下单返回 503 `pay_slots_exhausted` 与 `Retry-After`

#### Scenario: 幂等重放

- **WHEN** 同 (app, idempotency_key) 同载荷重放，或不同载荷重放
- **THEN** 前者返回原订单 200；后者返回 409 `pay_idempotency_conflict`

#### Scenario: 已确认订单不可关单

- **WHEN** 对 CONFIRMED 或 DISPUTED 订单调用关闭
- **THEN** 返回 409 且不改变订单

