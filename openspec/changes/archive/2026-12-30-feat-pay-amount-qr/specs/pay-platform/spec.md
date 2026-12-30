# pay-platform Specification (delta: feat-pay-amount-qr)

## ADDED Requirements

### Requirement: 按金额收款码库

`static_qr_alipay` 渠道配置 SHALL 支持可选的 `amountQrCodes`（金额分 → 收款码 payload 映射，字符串
键为 1..9999999999 的十进制整数分，值为合法支付宝收款码内容，最多 1000 条）；配置以密文存储，
`config_meta` 只输出条数 `amountQrCount`，不得输出链接。

#### Scenario: 按订单应付金额取码

- **WHEN** 订单 `payable_cents` 在渠道 `amountQrCodes` 中有对应条目（如 `1003` → 专属码链接）
- **THEN** 收银台 `/api/public/v1/checkouts/{token}/qr.svg` 渲染该专属码；未命中时回退默认 `qrCodePayload`

#### Scenario: 非法金额码被拒绝

- **WHEN** 提交 `amountQrCodes` 含非整数键、0 或负数、非法收款码内容或超过 1000 条
- **THEN** 渠道创建/更新返回 422，不保存半成品
