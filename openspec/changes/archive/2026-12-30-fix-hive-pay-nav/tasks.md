# Tasks: fix-hive-pay-nav

## S. 规格

- [x] S1 `pay-platform` delta：ADD 3 个 Requirements（交易模块子导航与入口 / 交易总览指标卡可跳转 / 对账页签按能力显示：pay:admin 或 pay:reconcile+pay:operate）
- [x] S2 `openspec validate fix-hive-pay-nav --strict --json` 有效且无新增 >500 字 WARNING

## W. 前端

- [x] W1 `PayApp` 容器新增交易子导航（shadcn `Tabs` + `TabsList variant="line"` + `TabsTrigger render={<NavLink/>}`，`aria-label="交易模块视图"`）；按 pathname 计算激活页签（详情页归所属列表页签）；`对账中心` 仅 `can("pay:admin") || (can("pay:reconcile") && can("pay:operate"))` 显示
- [x] W2 总览页指标卡改为 Link 卡（交易应用/交易渠道/待支付订单/终止的通知投递 → 对应列表或筛选列表入口），保留原五态与文案
- [x] W3 单测：`pay-nav.test.tsx`（8 例：`pay:read` 显示 6 页签（无对账中心）、`pay:reconcile`+`pay:operate` 显示对账中心、仅 `pay:reconcile` 隐藏、`pay:admin` 显示、`/pay/apps/:id`·`/pay/channels/:id`·`/pay/orders/:id` 激活所属页签、总览四张指标卡链接与筛选参数）；更新受影响既有测试
- [x] W4 `pnpm --filter @fde2e-hive/web test`、`pnpm typecheck`、`pnpm --filter @fde2e-hive/web build` 全绿；对比度 `pnpm audit:contrast` 通过

## V. 复核与收尾

- [x] V1 独立子代理复核，P0/P1 清零
- [x] V2 归档 change、PR 合并 main、fde2e 指针更新并部署验证（生产 `/pay/channels` 可达）

## 归档记录（2026-12-30）

- 合并提交：PR #36 squash `a6fe74a`（base `fcb158a` #35）；fde2e 指针 `1633b62df`。
- 复核：独立子代理 round1 MERGE（P0=0/P1=0，4 个 P2）；P2 修复后 delta 复核 MERGE（对账页签门与服务端一致 `pay:admin || (pay:reconcile && pay:operate)`、移除死字段 `need`、TabsList 窄屏 `overflow-x-auto`、补 `/pay/apps/:id` 与 reconcile-without-operate 用例）。
- 部署：`HIVE_TAG=go-202612300947` 重部署 web bundle（assets `pay-app-DqWkcPOJ.js` 含「交易模块视图」）；生产实测 `hive.fde2e.com/pay` 渲染 7 个页签、点击「交易渠道」指标卡跳到 `/pay/channels` 并显示渠道。渠道连通性测试已 `ok=true`（应用已上线）。
