# Tasks: feat-pay-products-recharge-queue

## 1. pay-kit v0.2.0（signed tail + ParseEvent）

- [x] 1.1 `amount`：`MinTailSlot=-10`/`MaxTailSlot=10`/`TailSlotCount=21`/`MaxPayableCents=MaxCents+10`；`Slot.Validate`/`Valid` 接受 `-10..10`；`AssignCandidate` 按 `-1..-10` 后 `0` 后 `+1..+10` 扫描（`MinOffset`/`MaxOffset` 或 `MaxOffset` 语义，负偏移使 `BaseCents-|s| < 1` 时跳过）；`Allocation.PayableCents = BaseCents + int64(Slot)`；保留 `AllowZeroOffset`/`MaxOffsetZeroOnly` 兼容
- [x] 1.2 `webhook.ParseEvent`：去掉 `payable >= requested`，改为 `requested>=1 && payable>=1 && received>=0`
- [x] 1.3 单元测试覆盖负尾数优先、跳过会让金额 ≤0 的负偏移、零/正偏移回退、ParseEvent 负尾数接受与 0 拒绝
- [x] 1.4 更新 `docs/CONTRACT.md`、`CHANGELOG.md` 0.2.0，`go test -race ./...` 全绿，commit + tag `v0.2.0` + push（public repo）
- [x] 1.5 Hive `server/go.mod` 升级 `github.com/jixoai/pay-kit v0.2.0`（`go mod tidy`）

## 2. Hive 迁移 0056 与 PAY 核心

- [x] 2.1 迁移 `0056_pay_products_recharge_queue.sql`：`pay_orders` 金额 CHECK `payable_cents BETWEEN 1 AND 9999999999`；`pay_payment_slots` 金额 CHECK `1..9999999999`；`pay_products` 表（app_id/category/name/description/thumbnail_url/price_cents/credits_cents/status/sort_order/时间戳，唯一 `(app_id, category, name)`）；重建 `chat_recharge_orders`（product_id、快照名/分类/积分、状态 `queued|pending|credited|cancelled|expired`、可空 pay_order_id/payable_cents、activated_at/expires_at/closed_reason/cancelled_at/credited_at、部分唯一 `(account_id) WHERE status IN ('queued','pending')`、幂等键唯一）；Up 迁移生产 `chat.recharge_config.packs` → `pay_products`（category `chat-points`，价格/积分）并从配置 JSON 移除 packs；Down 文档化数据保留策略；迁移测试 `TestPayProductsRechargeQueueMigration056`（含 Up 转换、部分唯一冲突、金额 CHECK 放宽/Down）
- [x] 2.2 `pay` 包：`slots.go` 查询范围改为 `requested-10..requested+10`，`AssignCandidate` 传入有符号范围；`orders.go` `OrderCreateInput.ExactPayableCents`（显式渠道 + 精确金额，槽位检查占用/冷却，不接受冷却跳过，`CodeSlotsExhausted` 503）；`CloseOrderImmediate`（关闭 UNPAID/OPEN 订单、释放槽位且 `cooling_until = released_at`，幂等处理已关闭）；`ChannelAmountQRCodes(channelID)`、`AppChannelIDs(appID)` 导出；`ChannelAmountBusy`/`ChannelSlotForAmount`（无活跃占用且不在冷却）
- [x] 2.3 `paygateway/checkout.go`：`display` 增加 `tailKind`/`tailCents`（负=幸运红包，正=手续费，0 无）；页面文案「幸运红包 −¥0.01」/「手续费 +¥0.01」替代旧「含唯一识别尾数」；`qrBlurred` 状态（CLOSED/EXPIRED/DISPUTED）+ 页面二维码模糊与覆盖文案、隐藏核实按钮；`TestCheckoutTailKindAndBlur`
- [x] 2.4 `pay` 测试更新与新增：负尾数分配顺序（1000→999 幸运红包）、精确应付金额创建、CloseOrderImmediate 释放不冷却、`ChannelAmountQRCodes`
- [x] 2.5 更新 `server/api/openapi.json`（`hive spec emit`）、CLI 生成表（`hive gen`）

## 3. Hive 商品管理 API / 前端 / 帮助

- [x] 3.1 商品域：`pay/products.go`（列表/读/创建/更新/删除 + 动态 `qrPoolCount`/`qrPoolAvailable` + 审计 `pay.product.created/updated/deleted`）；HTTP `GET/POST /api/pay/products`、`GET/PUT/DELETE /api/pay/products/{id}`（pay:read/operate + 应用角色，`pay:admin` 全局）；DTO 严格 `DisallowUnknownFields` 或忽略 `qrPool` 字段；测试 `TestPayProductsAPI`（创建/列表/池计数/权限/跨应用 404/审计）
- [x] 3.2 CLI：`hive pay products list|get|create|update|delete` + `cli_operations.go` 映射 + `cli gen` + `chat recharge get|set` 去掉 packs
- [x] 3.3 Web 管理端：`/pay/products` 页面（列表 + 新建/编辑 Dialog：应用/分类/名称/描述/缩略图 URL/价格/积分/状态/排序；动态池计数展示；空/错/载入态），`PayApp` 路由 + `PayNav` 「商品」页签，`nav-items.ts` 路由元信息测试更新
- [x] 3.4 Web 圣杯：`/apps/chat` 移除 PageHeader description、全部 CardDescription/FieldDescription 说明段与 `·` 拼连（保留标签/按钮/状态/错误）；`chat-recharge-card` 去掉 packs 编辑改为指向 `/pay/products`（只保留启用开关 + 收款应用 + 前往商品链接）；`pay-help-dialog.tsx` 去掉 `SparklesIcon` 改用含义图标并改幸运红包文案；渠道页提示与订单 DTO `doc` 改幸运红包；测试更新 `chat-app.test.tsx`/`chat-recharge-card.test.tsx`/`pay-help.test.tsx`
- [x] 3.5 `audit_allowlist` 新键（`productId`/`name`/`category`/`thumbnailUrl`/`priceCents`/`creditsCents`/`qrPoolCount`）与 `audit.Summary` 标签

## 4. Hive Chat 充值（商品 / 充值订单 / 队列 / WS）

- [x] 4.1 配置简化：`chat_recharge.go` 只存 `{enabled, payAppId}`；`GET /api/chat/config` `config.recharge={enabled}`；`GET/PUT /api/apps/chat/recharge-config` 去除 packs 校验；PUT 启用校验绑定渠道；`TestChatRechargeConfigValidation` 更新
- [x] 4.2 `chat_products.go`：`GET /api/chat/products/categories`、`GET /api/chat/products?category=&limit=&offset=`（chat Bearer，category 必填，列 listed 商品 + `qrPoolCount`/`qrPoolAvailable` + `minPayableCents`/`maxPayableCents`），未启用 503；`TestChatProductsList`
- [x] 4.3 充值订单与队列 `recharge_queue.go`：创建（`productId, amountCents?, idempotencyKey?, replace?`）— 单活跃单约束（`replace` 取消旧单/否则 409 + `details.activeOrder`）、同幂等键重放 200、二维码池模式候选金额（渠道 `amountQrCodes` ∩ `[price-10,price+10]` ∩ 无活跃槽位且无冷却，按 `-1..-10,0,+1..+10`）→ 精确 PAY 订单 5 分钟（`recycle_at=activated_at+2min`）、全部被锁 → `queued`；无池 → `amountCents` 校验（缺省 400 details `minPayableCents`/`maxPayableCents`）＋占用冲突 → queued 或 409；`GET /api/chat/recharge/orders/current`、`GET /api/chat/recharge/orders`、`POST /api/chat/recharge/orders/{id}/cancel`；sweeper `RunRechargeQueueSweep(ctx, now)`（过期 5min、回收 >2min 最早 pending 且队列非空、释放后给队列头分配）+ 生产 1s ticker（`main.go` 的 `hive serve` 进程启动；`hive serve pay` 只服务网关不跑 sweeper，`HIVE_RECHARGE_SWEEP_INTERVAL_MS` 环境变量可调间隔）；Webhook 金额校验改 `requested==price && payable∈[price-10,price+10] && received>=payable`；`TestChatRechargeQueueLifecycleAndSweep`/`TestChatRechargeOrderReplaceAndConflict`/`TestChatRechargeManualAmountFallback`/`TestChatRechargeWSStateMachine` + 复核回归 `TestChatRechargeConcurrentSameIdempotencyKey`/`TestChatRechargeReplaceKeepsOrderOnValidationFailure`/`TestChatRechargeQueueUsesSnapshotPriceAfterReprice`/`TestChatRechargeWSSubscribeReplaceAndPing`（含 2min 最早 pending 回收重分配、5min 过期、取消释放、替换、池空手动金额、队首 ≤5s queue_head_soon 推送、WS subscribe 替换/ping、并发同幂等键、改价后快照价）
- [x] 4.4 `recharge_ws.go`：raw 路由 `GET /api/chat/recharge/ws`（`websocket.Accept`），首帧 `hello {token}`（chat_sessions 校验，失败 4401），`subscribe {productId}` → 推送初始与变化后的 `recharge.state`（`phase`, `order`, `etaAt`, `etaSeconds`, `qrPoolAvailable`, `position`）；状态计算：`manual_amount`（池 0）、`order_active`、`queued`（eta=最早的队列可分配来源：活跃 pending 的 `recycle_at` 或 `expires_at`，或未占用金额立即）、`queue_head_soon`（队首且 eta ≤5s）、`pool_busy`（非队首/无 eta）；审批后 notify 推送（sweep/下单/取消/webhook 触发 `notifyRechargeProduct(productID)`）；测试 `TestChatRechargeWSStateMachine`（token 无效 4401、订阅收初始状态、下单/回收后收到推送、队首 ≤5s `queue_head_soon`）
- [x] 4.5 服务接线：`chatAuthMiddleware` 仅对 `/api/chat/` 生效（WS 首帧自行鉴权，路径 `/api/chat/recharge/ws` 走 raw chi 路由；sessionMiddleware 已放行 `/api/chat/` 前缀）；`publicAPIPaths` 视需要登记；`cli_operations.go` 新 chat 操作标 browser + reason；`audit` 标签 `chat.recharge.order.cancelled/expired/recycled`、`chat.recharge.queue.assigned`
- [x] 4.6 `server/api/openapi.json` 重生成、`hive spec check`、`hive gen --check`、Go 全量测试 `go test ./... -count=1` 绿

## 5. 部署配置 nginx

- [x] 5.1 `deploy/hive/nginx/account.fde2e.com.conf` 与 `hive.fde2e.com.conf` 增 `location = /api/chat/recharge/ws`（WS Upgrade/Connection map + `proxy_read_timeout 3600s`）；`nginx-config.test.mjs` 断言更新并通过

## 6. chat-client（fde2e-chat-client）

- [x] 6.1 `services/hive.ts` 类型与 API：`HiveProduct`/`HiveProductCategory`、`fetchHiveProducts(category, limit, offset)`、`fetchHiveProductCategories()`、`createHiveRechargeOrder(productId, {amountCents?, idempotencyKey?, replace?})`（409 activeOrder 细节）、`fetchHiveCurrentRechargeOrder()`、`fetchHiveRechargeOrders(limit)`、`cancelHiveRechargeOrder(id)`、`rechargeWsUrl()`（`__HIVE_API_ORIGIN__` http→ws `/api/chat/recharge/ws`）
- [x] 6.2 `services/rechargeQueue.ts`：WS 客户端（hello/subscribe/state 回调/指数退避重连/token 变更重建/卸载关闭），状态机类型与文案辅助（`pool_busy`→「收银正忙，预计 HH:MM 之前给您分配订单」，`queue_head_soon`→「请稍等，预计 N 秒内给您分配订单」）
- [x] 6.3 UI：`HiveAccountDialog` 内「充值积分」改为视图切换（去掉嵌套 Modal）：分类 Tab → 商品列表（缩略图/名称/描述/价格/积分，分页加载更多）→ 去支付：有充值中订单弹提示（取消旧单并新建 / 继续原订单）；充值中订单面板（金额含幸运红包说明、收银台链接二维码/按钮、倒计时 2 分钟回收与 5 分钟失效、取消订单按钮）；最近订单列表（状态/取消）；队列倒计时来自 WS 并自动切换；无池商品金额输入（范围 ±0.10）；`config.ts` `hiveRecharge={enabled}` 类型更新
- [x] 6.4 i18n zh/en 新 key（去掉冗余说明文案，保留状态/错误/按钮）；`services/rechargeReturnRefresh.ts` 不变
- [x] 6.5 探针：更新 `scripts/trade-ui-probe.mjs`；新增 `scripts/recharge-probe.mjs`（类型、文案模板、倒计时格式化、409 activeOrder 分支、replace 请求体、WS state 处理、mock 广播）；`npm run type` + `npm run lint` + 探针全绿；`HIVE_API_ORIGIN=https://account.fde2e.com npm run build`

## 7. 复核 / 集成 / 交付

- [x] 7.1 独立子代理复核 Hive（含 pay-kit 变更点）与 chat-client → 修 P0/P1/P2 → `VERDICT: MERGE`（禁 Codex）：Hive r2 + rebase delta 均 MERGE（PR #49 → 6a03187f）；chat-client r3 MERGE（PR #2 → cedc8f1）
- [x] 7.2 合并（rebase/squash）、部署 Hive（迁移 0056 应用到生产）、部署 chat 静态包（合并当前 UI 批次与充值包）、更新 nginx 并 reload：prod `fde2e/hive:go-202612311709`（schema 58，0056 applied，3 packs→products）；chat bundle `main.f941617d.js`
- [x] 7.3 生产 E2E（脚本 + 每步截图 + HTML 报告）：/pay/products 上架商品与池计数、/apps/chat 精简后页面、chat 商品列表/分类/去支付/充值中订单二维码（负尾数幸运红包）/倒计时/取消/替换提示/手输金额回退（本地池为空或临时配码）、WS 队列状态、收银台二维码打码：41 步 PASS、33 图 UNCOVERED=0 → https://alpha-hive-lucky-redpack-recharge-e2e-20261231.fde2e.com/report.html
- [x] 7.4 归档 OpenSpec change、fde2e 指针、E2E-REPORTS 索引、alpha 报告、记忆更新
