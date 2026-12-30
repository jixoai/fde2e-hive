# pay-platform Specification (delta: fix-pay-channel-partial-config)

## ADDED Requirements

### Requirement: 渠道配置局部更新

`PUT /api/pay/channels/{id}` 的 `config` SHALL 按局部更新处理：省略或留空（空字符串）的
`alipayAppId`/`privateKeyPem`/`alipayPublicKeyPem`/`qrCodePayload`/`endpoint`/证书 SN 保持已存密文值，
仅非空字段替换；`amountQrCodes` 省略（nil）保持既有码库、显式 `{}` 清空、非空整体替换。
创建（`POST /api/pay/channels`）仍要求四项渠道配置必填。

#### Scenario: 只改按金额收款码

- **WHEN** 渠道归属账号在详情页只填「按金额收款码」并保存（其余四项留空）
- **THEN** 请求体只含 `config.amountQrCodes`；服务端合并既有密文配置、校验通过后保存，应用 ID/私钥/公钥/默认收款码保持不变

#### Scenario: 全空不提交

- **WHEN** 详情页编辑配置未填写任何字段且未勾选清空按金额收款码就点击保存
- **THEN** 前端提示「请至少填写一项要修改的配置」且不发起 PUT

### Requirement: 应用凭据按需查看口径

应用凭据（API 密钥、通知签名密钥、易支付凭据）明文 SHALL 在创建/轮换响应中返回，并可在应用详情页
按 `pay:secrets` 能力按需短时查看（仅浏览器会话、60 秒自动清除、审计不含值）；前端创建弹窗、轮换提示、
CLI 帮助与 OpenAPI 文档 MUST NOT 宣称「仅显示一次/只显示一次」。

#### Scenario: 创建应用后仍可查看

- **WHEN** 持 `pay:secrets` 的管理员创建应用并在弹窗点击「完成」后再打开应用详情页
- **THEN** 详情页密钥区提供「查看」入口获取明文；创建弹窗文案说明之后可在详情页按需再次查看

#### Scenario: 无 pay:secrets 仍不可见

- **WHEN** 持 `pay:read` 的账号打开应用详情页
- **THEN** 查看按钮禁用并提示需要「查看交易密钥」能力，不发起 `secrets/.../view` 请求
