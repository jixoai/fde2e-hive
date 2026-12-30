# pay-platform Specification Delta

## ADDED Requirements

### Requirement: PAY 使用帮助 Modal

交易模块子导航 SHALL 提供「使用帮助」入口，打开帮助 Modal，包含「绑定渠道」与「创建应用后如何使用」
两个页签；每个页签 MUST 以可复制的 AI 提示词（提示词优先）为第一内容，其次给出人工步骤或协议文档。
帮助内容 MUST 覆盖：创建支付宝个人收款码渠道（应用 ID、应用私钥、支付宝公钥、收款码内容、按金额收款码、
测试连通性、局部更新）与应用的渠道绑定（通知回调域/回跳域、添加渠道、分配模式、保存绑定）；应用对接
原生 API v1（`PERPAY-HMAC-SHA256` 签名头与签名原文、下单字段、收银台链接、查询/关单）与
`perpay:webhook:v1` 回调（验签原文、事件体、4 字段 ACK、重试规则）以及易支付 V1/V2 备选。

#### Scenario: 打开帮助查看绑定渠道提示词

- **WHEN** 可进入 /pay 的账号在交易模块子导航点击「使用帮助」
- **THEN** 打开帮助 Modal 并默认展示「绑定渠道」页签：顶部有提示词说明与「复制」按钮，提示词原文可整段复制，人工步骤列在其后

#### Scenario: 切换创建应用后如何使用

- **WHEN** 用户在帮助 Modal 切换到「创建应用后如何使用」页签
- **THEN** 展示对接提示词（含 `PERPAY-HMAC-SHA256`、`X-PerPay-Signature`、`/api/v1/orders`、`perpay:webhook:v1`、`perpay:webhook-ack:v1`、`PAYMENT_CONFIRMED`）与对接文档要点（凭据获取、下单、查询/关单、回调与 ACK、易支付备选、回调域规则）

### Requirement: 收银台返回商户链接

公开收银台页 SHALL 在订单配置了 `return_url` 时展示「返回商户」链接（指向 `/checkout/{token}/return`，
由网关 302 回跳 `return_url`）；公开状态 JSON MUST 仅暴露相对路径 `returnPath`，不得暴露商户回跳主机。

#### Scenario: 配置了 return_url 的订单

- **WHEN** 买家打开带 `return_url` 订单的收银台页面
- **THEN** 页面渲染「返回商户」链接（href=`https://pay.fde2e.com/checkout/{token}/return`），公开状态 JSON 含 `returnPath=/checkout/{token}/return` 且不含商户回跳域名

#### Scenario: 未配置 return_url 的订单

- **WHEN** 订单未配置 `return_url`
- **THEN** 收银台不渲染「返回商户」链接，公开状态 JSON 的 `returnPath` 省略
