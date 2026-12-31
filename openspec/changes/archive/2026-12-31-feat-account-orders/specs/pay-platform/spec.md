# pay-platform Specification (delta: feat-account-orders)

## MODIFIED Requirements

### Requirement: 收银台与订单状态

系统 SHALL 为每笔订单分配唯一应付金额（原价 ± 尾数，`-0.10..+0.10` 元，优先负尾数「幸运红包」，
受渠道槽位与冷却约束）或接受显式精确应付金额（充值商品池已选定），并提供收银台展示与轮询状态；
订单 SHALL 支持幂等键与商户单号去重、关闭、过期；金额字段 MUST 区分下单金额、应付金额与实收金额；
收银台 token MUST 为 32 字节 base64url 高熵随机、不携带 PII、按 IP 限流；订单表 SHALL 保存
`checkout_token_hash`（唯一）以按 token 查单并保存密文 token 供重放复用；幂等重放与易支付重复查询
MUST 返回同一 `checkout_url`；用户订单（`chat_recharge_orders` 等归属于账号的订单）SHALL 由用户端 `/api/me/orders` 只读本人订单并支持取消（见 account-orders）。

#### Scenario: 尾数防冲突

- **WHEN** 同一渠道同时存在多个待付订单且未指定精确应付金额
- **THEN** 每个订单的应付金额尾数互不相同；优先 `-0.01..-0.10`（幸运红包），负尾数耗尽后再用 `0` 与 `+0.01..+0.10`；
  槽位耗尽时下单返回 503 `pay_slots_exhausted` 与 `Retry-After`

#### Scenario: 幂等重放

- **WHEN** 同 (app, idempotency_key) 同载荷重放，或不同载荷重放
- **THEN** 前者返回原订单 200；后者返回 409 `pay_idempotency_conflict`

#### Scenario: 已确认订单不可关单

- **WHEN** 对 CONFIRMED 或 DISPUTED 订单调用关闭
- **THEN** 返回 409 且不改变订单

#### Scenario: 收银台尾数文案与负尾数显示

- **WHEN** 订单应付金额小于原价（如原价 1000 分、应付 999 分）或大于原价
- **THEN** 收银台与公开状态 `display` 展示原价与「幸运红包 −¥0.01」或「手续费 +¥0.01」说明，金额相等时不展示尾数说明

#### Scenario: 已关闭/过期/争议订单收银台

- **WHEN** 订单 `checkout_status` 为 CLOSED/EXPIRED 或 `payment_status` 为 DISPUTED
- **THEN** 收银台二维码打码（模糊 + 覆盖层文案）且不再提供「我已支付，立即核实」按钮；公开状态 JSON 含 `qrBlurred=true`
