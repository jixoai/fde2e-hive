# pay-platform Specification Delta

## MODIFIED Requirements

### Requirement: 收银台与订单状态

系统 SHALL 为每笔订单分配唯一应付金额（原价 ± 尾数，`-0.10..+0.10` 元，优先负尾数「幸运红包」，
受渠道槽位与冷却约束）或接受显式精确应付金额（充值商品池已选定），并提供收银台展示与轮询状态；
订单 SHALL 支持幂等键与商户单号去重、关闭、过期；金额字段 MUST 区分下单金额、应付金额与实收金额；
收银台 token MUST 为 32 字节 base64url 高熵随机、不携带 PII、按 IP 限流；订单表 SHALL 保存
`checkout_token_hash`（唯一）以按 token 查单并保存密文 token 供重放复用；幂等重放与易支付重复查询
MUST 返回同一 `checkout_url`。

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

## ADDED Requirements

### Requirement: 商品货架

PAY 控制面 SHALL 提供可上架商品 `pay_products`：归属交易应用，字段含分类 `category`、名称 `name`、
描述 `description`、缩略图 URL `thumbnailUrl`、价格 `priceCents`、可选到账 `creditsCents`、状态
`listed|unlisted`、排序。管理 API SHALL 为 `GET/POST /api/pay/products` 与
`GET/PUT/DELETE /api/pay/products/{id}`，能力/应用角色与既有交易资源同口径，写审计 `pay.product.*`，
CLI 投影 `hive pay products list|get|create|update|delete`。商品 MUST NOT 存二维码池字段。

#### Scenario: 上架商品与权限

- **WHEN** 管理员为应用创建 `{category:"chat-points", name:"100 积分", priceCents:1000, creditsCents:100, status:"listed"}`，或非 owner 且无 pay 能力账号访问商品 API
- **THEN** 创建 201 并写审计，列表可见；无权限列表 403/单商品 404，无 `pay:operate` 不能写；请求体带 `qrPool` 字段被拒绝为 422（未知字段校验）

### Requirement: 商品二维码池动态过滤

商品二维码池 SHALL 动态由所属应用绑定的启用渠道统一「按金额收款码」（`amountQrCodes`）按金额区间
`[priceCents-10, priceCents+10]` 过滤得到，仅用于展示；商品 DTO MUST 只回动态计数 `qrPoolCount`（区间内
已配码数）与 `qrPoolAvailable`（当前无活跃占用且不在冷却的码数）。

#### Scenario: 动态池计数

- **WHEN** 商品价格 1000 分，渠道 `amountQrCodes` 含 990、999、1000、1005、1011
- **THEN** 商品 DTO `qrPoolCount=4`（1011 超出区间不计）；某个金额被活跃订单占用时 `qrPoolAvailable` 减 1

### Requirement: PAY 帮助文案与 UI 精简

PAY 帮助 Modal、渠道页与订单 DTO 的尾数口径 SHALL 改为「幸运红包（原价 −0.01..−0.10，必要时 +0.01..+0.10
手续费）」；帮助 Modal MUST NOT 使用 Sparkles 等装饰图标；`/apps/chat` 管理页 MUST 移除页面/卡片/字段说明文字
（帮助信息只放 Modal 或 tooltip）。

#### Scenario: 文案与图标

- **WHEN** 打开 /pay 帮助 Modal 或查看渠道表单/订单 DTO
- **THEN** 文案描述幸运红包与手续费区间，不出现「原价+0.01..0.99」旧口径；Modal 内不含 Sparkles 图标

#### Scenario: /apps/chat 说明文字清除

- **WHEN** 渲染 /apps/chat 管理页
- **THEN** 不渲染 `CardDescription`/`FieldDescription` 说明段与「·」拼连说明（字段标签/按钮/状态/错误除外）
