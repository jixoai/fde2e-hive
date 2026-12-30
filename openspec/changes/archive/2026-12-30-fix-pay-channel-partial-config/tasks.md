# Tasks: fix-pay-channel-partial-config

## S. 规格

- [x] S1 `pay-platform` delta：ADD 2 个 Requirements（渠道配置局部更新 / 应用凭据按需查看口径）
- [x] S2 `openspec validate fix-pay-channel-partial-config --strict --json` 有效且无新增 >500 字 WARNING

## B. 后端

- [x] B1 `UpdateChannel` 读取现有密文配置做局部合并：空/省略的 `alipayAppId`/`privateKeyPem`/`alipayPublicKeyPem`/`qrCodePayload`/`endpoint`/`appCertSn`/`alipayRootCertSn`/`expectedAlipayCertSn` 沿用旧值；`amountQrCodes` nil 保留、`{}` 清空、非空替换；再走 `validateChannelConfig` 与密封
- [x] B2 `TestUpdateChannelPartialConfigMerge`：只传 `AmountQRCodes` 保留四项与默认码；只传 `QRCodePayload` 保留私钥/公钥/appId；`{}` 清空
- [x] B3 `TestPayChannelAmountQRCodesHTTP` 增仅 `amountQrCodes` 的 PUT 透传；OpenAPI `spec emit` 重生成（doc 文案）

## W. 前端

- [x] W1 `PayChannelUpdateInput.config` → `Partial<PayChannelConfigInput>`；详情页 `saveConfig` 只提交非空字段，全空提示不提交；帮助文案改「留空保持不变」
- [x] W2 `channel-detail-page` 仅填金额码保存（PUT body 仅 `config.amountQrCodes`）、全空拦截 单测
- [x] W3 应用凭据文案：`apps-page.tsx` 创建弹窗/说明、`app-detail-page.tsx` 轮换/密钥说明去掉「仅显示一次」，改为「之后可在详情页按需查看」；`pay-apps.test.tsx` 断言更新

## C. CLI

- [x] C1 `cli/internal/cmd/pay.go` 创建/轮换警告与帮助文案去掉「仅显示一次」

## V. 复核与收尾

- [x] V1 独立子代理复核，P0/P1 清零
- [x] V2 归档 change、PR 合并 main、部署生产验证
