# Proposal: feat-pay-help-and-chat-recharge

## Why

Owner 2026-12-30 提出两件事：

1. `/pay` 缺少使用帮助入口：绑定渠道（AI 操控浏览器做完过，但没有可复用提示词；
   人工也能做但没有步骤文档）与「创建应用后如何使用」都缺文档，希望用一个 Modal 提供
   教程，**优先提供提示词，其次提供文档**。
2. 「试着把 chat.fde2e.com 接上充值」：chat 登录用户的积分（`magpie_user_keys.balance_cents`
   = Magpie total cost 上限）目前只能由管理员在 `/apps/points` 手动分发，没有用户自助充值路径。
   选择方案 1：**PAY 联动自动充值** —— 用户在 chat 选积分包下单 → PAY 订单/收银台付款 →
   PAY 对账确认 → `PAYMENT_CONFIRMED` webhook 回调 Hive → 验签后自动提高积分上限并入账。

## What Changes

1. **PAY 帮助 Modal**：交易模块子导航右侧新增「使用帮助」按钮，打开 Modal（两个页签）：
   - 「绑定渠道」：可复制的 AI 浏览器助手提示词（创建支付宝个人收款码渠道 → 测试连通性 →
     应用渠道绑定），其次给出人工步骤清单与字段速查。
   - 「创建应用后如何使用」：可复制的 AI 编码助手对接提示词（原生 API v1 签名下单、收银台、
     查询/关单、`perpay:webhook:v1` 验签与 ACK、易支付备选），其次给出对接文档要点。
2. **Chat 积分充值后端**：
   - 迁移 0054：`chat_recharge_orders` 表（充值订单 ↔ PAY 订单 1:1、积分包快照、credits/price、
     `pending → credited` 状态与幂等键唯一索引）；`points_ledger.reason` CHECK 增加 `recharge`
     （附 `ref_id` 唯一索引防重复入账）。
   - 配置：`settings` 键 `chat.recharge_config`（启用开关、收款交易应用 id、积分包列表）；
     管理员 API `GET/PUT /api/apps/chat/recharge-config`（启用时校验应用 active、通知回调域与
     Hive 同主机、回跳域已配置、已绑定至少一个启用渠道；写入与审计同事务）；
     CLI `hive chat recharge get|set`（OpenAPI 投影 + 生成表）。
   - 下单：`POST /api/chat/recharge/orders`（chat Bearer）按积分包创建 PAY 订单
     （notify_url=`<HIVE_ORIGIN>/api/chat/recharge/pay-webhook`，return_url=`<return_origin>/?recharge=return`，
     metadata 不含 PII），返回 `checkoutUrl` 与过期时间；同账号 + 幂等键重复提交幂等返回同一订单。
   - 回调：`POST /api/chat/recharge/pay-webhook`（raw 路由、匿名登记 publicAPIPaths，perpay:webhook:v1
     验签，±5 分钟窗口）；按 `order_id` 定位充值订单并校验 app 归属、商户单号、金额与 PAY 订单
     `CONFIRMED` 状态；在 `FOR UPDATE` 与 `magpie-binding:<account>` 咨询锁内：提高 Magpie total cost
     上限并置 on（`tradeGatewaySync`）、更新 `magpie_user_keys` 余额与用量缓存、写
     `points_ledger(reason='recharge', ref_id=充值订单 id)`、`chat_recharge_orders.status=credited`、
     审计 `chat.recharge.credited`、写 `account:<id>` 事件（`points.recharged`）；成功返回严格 4 字段
     ACK JSON；重复回调幂等 ACK 不再入账；`PAYMENT_DISPUTED` 仅记审计不自动扣回。
   - 运行时配置：`GET /api/chat/config` 的 `config.recharge` 下发启用状态与积分包（登录者可见）。
3. **Chat 客户端充值 UI**：账号弹窗（`HiveAccountDialog`）在积分区新增「充值积分」入口 →
   积分包选择 Modal → 创建充值订单 → 整页跳转 PAY 收银台；从收银台 `?recharge=return` 回跳后
   轻量刷新积分并提示；`points.recharged` SSE 事件驱动积分/流水刷新；收银台页对配置了
   `return_url` 的订单显示「返回商户」链接（经网关 `/return` 302）。
4. **测试**：Go `TestChatRechargeConfigValidation` / `TestChatRechargeOrderAndWebhookCredit`
   （验签失败 401、金额不符 422、跨应用归属 404、未知订单 503 可重试、正常入账一次、重放幂等、DISPUTED 仅审计）、迁移
   `TestChatRechargeMigration054`（Up/Down/校验）、网关 checkout 返回链接断言；
   Web `pay-help.test.tsx`、`chat-recharge-card.test.tsx`；chat 客户端 `trade-ui-probe.mjs` 更新。
5. **文档/规格**：`pay-platform` 新增「PAY 使用帮助 Modal」「收银台返回商户链接」；
   `chat-app` 新增「Chat 积分充值配置与下单」「Chat 积分充值 PAY 回调入账」；
   `magpie-service` 新增「充值到账同步 Magpie 上限与缓存」。

## Impact

- 后端：`server/db/migrations/0054_chat_recharge.sql`、`server/internal/httpapi/chat_recharge.go`、
  `chat_auth.go`（runtime config recharge）、`server.go`（raw 路由 + `PayPublicURL`）、
  `cli_operations.go`、`security_audit.go`（审计 meta 白名单）、`audit.go`/`humanize.go` 标签、
  `server/internal/pay/exports.go`（`WebhookSigningSecret`）、`server/internal/paygateway/checkout.go`、
  `server/cmd/hive/main.go`。
- CLI：`cli/internal/cmd/chat.go` + `chat_recharge.go`、`operations_generated.go`。
- 前端：`apps/web/src/routes/pay/pay-help-dialog.tsx`、`pay-nav.tsx`、
  `apps/web/src/routes/apps/chat/chat-recharge-card.tsx`、`chat-app.tsx`、`chat/chat-hooks.ts`、
  `lib/api.ts`。
- Chat 客户端（独立仓库 fde2e-chat-client，分支 feat/chat-recharge）：`services/hive.ts`、
  `services/config.ts`、`components/auth/HiveAccountDialog.tsx`、`HiveAuth.module.css`、
  `app/App.tsx`、`services/trade/store.ts`、`i18n/{zh,en}.ts`、`scripts/trade-ui-probe.mjs`。
- 契约：`server/api/openapi.json` 重生成（新增 3 个操作、`/api/chat/config` 响应含 recharge）。
- 运维：生产需为 FDE2E-Chat 交易应用配置通知回调域 `https://hive.fde2e.com`、回跳域
  `https://chat.fde2e.com`，并在 `/apps/chat` 启用积分充值；部署 Hive（`deploy-go.sh`）与
  chat 静态包（`deploy-chat-static.sh`）。
