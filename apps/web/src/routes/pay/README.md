# Hive Web `/pay`（feat-hive-pay W 切片）

路由：`/pay`（总览）/ `pay/apps` / `pay/apps/:id` / `pay/channels` / `pay/channels/:id` /
`pay/orders` / `pay/orders/:id` / `pay/reconciliation` / `pay/notifications` / `pay/system`。
`router.tsx` 在 hive 管理端与 accounts 用户端两套子路由都注册 `/pay/*` 懒加载容器 `PayApp`（`pay-app.tsx`），
子路由由容器承接；导航项在 hive「应用」组与 accounts 扁平导航各一处（`capabilityAny: pay:read | pay.app:*`），
动态详情页由 `routeMetaFor` 的 `:param` 模板匹配出面包屑。

## 信息架构

- 总览：系统状态 + 指标（应用/渠道/待支付/终止通知）+ 最近订单 + 待处理通知；空资源给创建入口。
- 应用：列表 → 详情（基本信息 / 密钥区 / 渠道绑定 / 易支付凭据 / 账号分配 / 停用）。
- 渠道：列表 → 详情（状态与查账节奏 / 只写渠道配置 / 连通性测试 / 停用）；`alipay_merchant` 选项禁用并标注「后续支持」。
- 订单：列表（应用/渠道/支付状态/结算状态筛选回写 URL、CSV 导出透传筛选）→ 详情（事件、人工认款、撤销确认、关单）。
- 对账中心：待认款候选 / 对账异常 / 全部流水（`/api/pay/entries?state=`）。
- 通知投递：按状态/应用筛选，重试与补发（确认对话框）。
- 交易系统：系统状态 / 手动查账（pay:admin）/ 交易审计（pay:admin，跳 `/audit`）。

## 权限口径

- 入口：`pay:read` 或任一分配派生 `pay.app:<appid>:<role>`（`PayEntryGate`，`can` 支持 `:*` 前缀通配）；
  双入口均可进入（hive 管理端与 accounts 用户端），企业 external 账号可被授予 `pay:read/operate/secrets/reconcile`
  （`realm_scope=both`）或被分配应用角色，`pay:admin` 仅 internal。
- 写动作：建应用/渠道与渠道配置需全局 `pay:operate`；应用内写路由需「全局 `pay:operate` 或任一 operate+ 分配」且 `myRole` 达到要求（manage 可编辑配置/绑定/分配/轮换密钥、operate 可关单/重试通知；只读 owner 的 `myRole` 由服务端投影为 `read`，不显示写入口）；`pay:secrets`（查看/轮换密钥明文；**查看明文仅浏览器会话**，机器凭据 403；60s 自动清除、`visibilitychange` 隐藏清除、关闭清除）；`pay:reconcile`（人工认款/撤销确认，带 `operation_id` 幂等键与 `expectedVersion` 乐观锁）；`pay:admin`（手动查账、审计、全局视图）。
- 实时：`GET /api/pay/events/stream`（SSE，PG NOTIFY `pay_events` 触发器驱动，覆盖 `hive serve pay` 独立进程写入）；`PayApp` 容器挂流，连通时关闭轮询，断线/不支持时 15s 轮询兜底。

## 五态与令牌

- 五态：加载骨架（`TableSkeletonRows` / `MobileCardSkeleton` / `Skeleton`）→ 空态（`EmptyState` 带主操作）→ 错误（`ErrorState` 可重试）→ 权限不足（`CapabilityDenied` / `PayForbidden`）→ 成功。
- 金额：后端整数分（`*Cents`），`formatCents` 统一 `¥0.00`；列表与详情用 `AmountTriple` 展示实收 / 应付 / 原价三栏并标注来源（`basis`：自动匹配/人工确认/无来源）。
- 视觉：solid-glass + shadcn base-nova 官方件（Table/Card/Dialog/Select/Switch/Tabs/Alert/Input/Textarea/Button/Badge/Empty/Skeleton）+ 语义令牌 + lucide 单色；无硬编码色；移动端 <1024 卡片化。
- 数据契约：只调用 `server/internal/httpapi/pay.go` 的既有 `/api/pay/*` operation（含 `pay-events-stream`，`lib/pay-api.ts` 对齐）；不造后端没有的端点。
- 设计依据：按现有 Hive 设计语言（`docs/VISUAL-CONTRACT.md` §3 骨架/密度/断点、§5 五态、`glass.css` 语义令牌）实现；本切片未跑 OpenDesign 评审。
