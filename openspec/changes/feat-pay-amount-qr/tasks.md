# Tasks: feat-pay-amount-qr

## S. 规格

- [x] S1 `pay-platform` delta：ADD Requirement「按金额收款码库」（渠道 `amountQrCodes` 可选映射 + 校验 + 上限；收银台 `qr.svg` 按订单 `payable_cents` 取码、未命中回退默认 `qrCodePayload`；不暴露码库）
- [x] S2 `openspec validate feat-pay-amount-qr --strict --json` 有效且无 >500 字 WARNING

## B. 后端

- [x] B1 `pay.ChannelConfig` 增 `AmountQRCodes map[string]string`（json `amountQrCodes,omitempty`）；`validateChannelConfig` 校验键为 1..9999999999 整数、值为合法收款码 payload、条数 ≤1000；`config_meta` 写 `amountQrCount`（不含链接）
- [x] B2 `pay.Store.ChannelCodePayloadForAmount(ctx, channelID, payableCents)`：命中 `amountQrCodes[decimal(payable)]` 则返回之，否则回退 `QRCodePayload`；保留 `ChannelCodePayload`
- [x] B3 `paygateway.publicCheckoutQRSVG` 按 `order.PayableCents` 调 `ChannelCodePayloadForAmount`
- [x] B4 `httpapi`: `payChannelConfigBody.AmountQRCodes` + `domain()` 透传；OpenAPI `go run ./cmd/hive spec emit`
- [x] B5 测试：pay 校验（键/值/上限/默认回退）、`ChannelCodePayloadForAmount` 命中/回退、gateway QR 按 payable 取码（两不同码 SVG 不同）、既有 gateway/pay 测试回归（隔离库 `hive_pay_amount_qr`）

## W. 前端 / CLI

- [x] W1 `pay-api.ts` `PayChannelConfigInput` 增 `amountQrCodes?: Record<string,string>`；渠道创建/编辑表单加「按金额收款码（可选）」文本区（每行 `10.03=https://qr.alipay.com/...`），解析/校验/序列化；详情页展示已配金额码数量，编辑时可勾选「清空现有按金额收款码」显式发送 `{}`；单测
- [x] W2 CLI `pay channels create --config` 帮助补充 `amountQrCodes` 示例；`TestGeneratedTableFresh` / `gen --check` 通过
- [x] W3 `pnpm --filter @fde2e-hive/web test`、typecheck、build、contrast 全绿；`cd server && go run ./cmd/hive spec check` 通过

## 实现记录（2026-12-30）

- B1 `ChannelConfig.AmountQRCodes map[string]string`（json `amountQrCodes,omitempty`）；`validateAmountQRCodes` 规范化十进制键（1..9999999999，规范化后重复键拒绝，单测含 `"01003"`/`"1003"` 与前后空白键）并校验 `kitqr.ValidatePayload`、上限 1000；`config_meta` 增 `amountQrCount`（无链接）。
- B2 `ChannelCodePayloadForAmount(ctx, channelID, payableCents)` 命中 `amountQrCodes[decimal(payable)]` 否则回退 `QRCodePayload`；`UpdateChannel` 在 `Config.AmountQRCodes == nil`（省略）时保留既有码库，避免普通配置编辑清空（显式 `{}` 可清空）；`TestUpdateChannelAmountQRCodeLibrary` 覆盖保留/替换/清空，`TestPayChannelAmountQRCodesHTTP` 覆盖 HTTP DTO 透传与 422 `pay_invalid`。
- B3 gateway `publicCheckoutQRSVG` 改按 `order.PayableCents` 取码。
- B4 `payChannelConfigBody.AmountQRCodes` + `domain()` 透传；`spec emit` 已重生成 openapi（+7 行）。
- B5 测试：`TestAmountQRCodesValidation`（pay，校验/回退/上限/不泄露）、`TestCheckoutQRSVGSelectsAmountQRCode`（gateway，按 payable 命中专属码 → SVG 与默认码不同）；`TEST_DATABASE_URL=…/hive_pay_amount_qr go test ./internal/pay ./internal/paygateway` 全 ok。
- W1 前端：`pay-api.ts` `amountQrCodes`、渠道创建表单「按金额收款码（可选）」文本区（每行「金额=链接」→ 分键）、详情页显示条数 + 编辑区（留空保持不变，勾选「清空现有按金额收款码」发送 `{}`）；`pay-channels.test.tsx` 覆盖解析/序列化/详情页省略与清空；web 全量测试、typecheck、build、contrast 40/40 全绿。
- W2 CLI `--config` 帮助示例补 `amountQrCodes`；`TestGeneratedTableFresh|TestOpenAPICoverage` 通过。
- W3 `hive spec check` OK；`openspec validate feat-pay-amount-qr --strict` 通过。

## V. 复核与收尾

- [ ] V1 独立子代理复核，P0/P1 清零
- [ ] V2 归档 change、PR 合并 main、fde2e 指针更新并部署；Owner 录 10.0x 码组后验证收银台二维码带金额
