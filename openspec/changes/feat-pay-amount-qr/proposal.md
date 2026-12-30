# Proposal: feat-pay-amount-qr

## Why

Owner 2026-12-30 调研结论：支付宝 App「收款码 → 设置金额」生成的是**独立二维码短链**（每条只绑定一个
金额，无模板可复用；实测 ¥10.00 → `https://qr.alipay.com/fkx199408nxiqtix9svw5a6`，¥10.03 →
`https://qr.alipay.com/fkx12439wgql77xurttpl4d`）。当前 `static_qr_alipay` 渠道只有一个通用收款码
`qrCodePayload`，买家扫码后必须**手动输入**收银台显示的应付金额（原价 + 尾数），容易输错金额导致对账
失败。按金额配置收款码库后，收银台可按订单 `payable_cents` 渲染预填金额的专属码，买家扫码即带金额。

## What Changes

1. 渠道配置 `ChannelConfig` 增加 `amountQrCodes`（`金额分 → 收款码 payload` 映射，字符串键整数分，
   值经 `kitqr.ValidatePayload` 校验；可选，缺省空）。Go 侧结构：
   `AmountQRCodes map[string]string`（json `amountQrCodes,omitempty`；键为十进制分字符串，1..9999999999）。
   校验：键必须是 1..9999999999 的十进制整数、值必须是合法支付宝收款码 payload；与 `qrCodePayload`
   相同；上限 ≤ 1000 条（避免配置膨胀）。
2. 收款码解析：`ChannelCodePayloadForAmount(ctx, channelID, payableCents)` —— 若 `amountQrCodes` 有
   该 `payableCents` 的条目则返回它，否则回退 `qrCodePayload`（兼容旧行为）。`ChannelCodePayload`
   保留（返回默认 `qrCodePayload`）。
3. 网关收银台：`publicCheckoutQRSVG` 改为按 `order.PayableCents` 调 `ChannelCodePayloadForAmount`；
   收银台 SSR/API 的 `qrUrl` 不变（同一 `/qr.svg` 路径按订单金额取码）；`epay` 返回的 `qrcode` 字段
   同样指向该 URL；不新增公开端点，不暴露金额码库内容。
4. 控制面/配置：`payChannelConfigBody` 增加 `amountQrCodes`（write-only，密封存储）；
   `config_meta` 额外输出 `amountQrCount`（条数，不含链接）；OpenAPI 重生成；CLI `--config` 文档
   示例补充；前端渠道创建/编辑表单新增「按金额收款码（可选）」输入（每行 `金额元=二维码链接`），
   保存时转成 `amountQrCodes`；详情页显示已配置金额码数量，编辑时可勾选「清空现有按金额收款码」显式清空。
5. 审计/日志仍不打印收款码内容；`config_meta` 不含完整链接。
6. 测试：pay 包 `validateChannelConfig` 金额码校验/键范围/非法 payload/超上限；`ChannelCodePayloadForAmount`
   命中与回退；gateway `qr.svg` 按订单 payable 选到对应码（SVG 内容与 payload 对应：用两个不同
   `qr.alipay.com/...` 链接断言渲染 SVG 不同且可解码或至少断言 `AmountQRCodes` 命中路径被调用——
   以 payload 渲染的 SVG 输出差分验证）；前端单测表单解析/序列化；OpenAPI/CLI 生成检查。

## Impact

- 后端：`server/internal/pay/channels.go`（ChannelConfig/validate/meta）、`server/internal/pay/exports.go`
  （`ChannelCodePayloadForAmount`）、`server/internal/paygateway/checkout.go`（按 payable 取码）、
  `server/internal/httpapi/pay.go`（DTO/domain 映射）、`server/api/openapi.json`（spec emit）。
- 前端：`apps/web/src/lib/pay-api.ts`（type）、`channels-page.tsx`、`channel-detail-page.tsx`（可选金额码输入/数量展示）、测试。
- CLI：`cli/internal/cmd/pay.go` 文档示例（`--config` JSON 支持 `amountQrCodes`，无需新 flag）。
- 数据：无迁移（`sealed_config` JSON 内新增可选字段，旧配置缺省兼容）。

## Non-Goals

- 不自动生成/申请收款码；码仍由 Owner 在支付宝 App 生成并粘贴链接。
- 不改查账/尾数匹配逻辑（金额文字与匹配仍按 `payable_cents`）。
- 不做图片上传/识图（仍粘贴链接文本）。
