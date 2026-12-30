# Proposal: fix-pay-channel-partial-config

## Why

Owner 2026-12-30 在渠道详情页只填「按金额收款码」保存时被前端拦截：
「四项渠道配置均需填写：应用 ID、应用私钥、支付宝公钥、收款码内容」。原实现把渠道配置更新当作
整体替换（`UpdateChannel` 直接 validate 传入的 `ChannelConfig`，前端每次都要重填四项只写字段），
而金额码库是之后追加的独立配置项，导致只改金额码必须先找回应用 ID/私钥/公钥/默认收款码重填。

同时 Owner 指出应用创建弹窗写「以下凭据仅显示一次」但应用详情页「密钥」区又能按需查看明文，
两处口径自相矛盾：服务端本来就是「创建/轮换响应返回明文 + 详情页按 `pay:secrets` 短时按需查看
（60 秒自动清除、审计不含值、仅浏览器会话）」，前端/CLI/文档文案却把它说成一次性。

## What Changes

1. 渠道配置更新改为**局部合并**：`PUT /api/pay/channels/{id}` 的 `config` 整体可省略；其中
   `alipayAppId`/`privateKeyPem`/`alipayPublicKeyPem`/`qrCodePayload`/`endpoint`/证书 SN 留空
   （空字符串/省略）保持已存密文值，只有非空字段替换；`amountQrCodes` 省略（nil）保持既有码库、
   显式 `{}` 清空、非空整体替换。创建（`POST`）仍要求四项必填。
2. 前端渠道详情页编辑配置：只提交本次填写的字段（留空项不进入请求体）；四项不再强制必填，
   仅当所有字段都未填写且未勾选清空时提示「请至少填写一项要修改的配置」；帮助文案改为「留空保持不变，
   填写则替换该项」。
3. 应用凭据文案口径统一为「按需查看」：创建弹窗、轮换确认/提示、详情页说明、CLI 帮助与警告、
   OpenAPI 字段 doc 去掉「仅显示一次/只显示一次/仅此处出现」；说明明文在创建/轮换响应返回，
   之后可在详情页按 `pay:secrets` 按需查看（短时展示、审计不含值）。
4. 测试：`TestUpdateChannelPartialConfigMerge`（省略字段保留、单改金额码保留四项、`{}` 清空）；
   `TestPayChannelAmountQRCodesHTTP` 增加仅提交 `amountQrCodes` 的 PUT；web 详情页「仅填金额码可保存」
   与「全空拦截」单测；`pay-apps.test.tsx` 断言创建弹窗不再宣称「仅显示一次」。
5. OpenSpec：`pay-platform` spec 新增「渠道配置局部更新」「应用凭据按需查看口径」两个 Requirement。

## Impact

- 后端：`server/internal/pay/channels.go`（`UpdateChannel` 合并现有密文配置）、
  `server/internal/httpapi/pay.go`（doc 文案）。
- 前端：`apps/web/src/lib/pay-api.ts`（`PayChannelUpdateInput.config` 改为 `Partial`）、
  `channel-detail-page.tsx`、`apps-page.tsx`、`app-detail-page.tsx`、测试。
- CLI：`cli/internal/cmd/pay.go` 文案。
- 契约：`server/api/openapi.json` 重生成；CLI 生成表不需变（只改 doc）。
- 数据：无迁移。
