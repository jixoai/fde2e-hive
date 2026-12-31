# Proposal: feat-hive-stats-rollout

## Why

Owner 2026-12-30 规则（`fde2e-frontend-standards/references/stats-cards.md`）以 `/sms` 为样板确认后，
要求把「可溯源统计卡」推广到整个 Hive：任何统计卡片/KPI 卡 MUST 有后端可溯源历史时序（按 UTC 日
分桶），卡内嵌迷你图、点击展开只读详情与按天明细；无历史时序的当前快照计数 MUST NOT 做成统计卡，
改为普通事实行/标签/链接行。本 change 对全站统计展示逐页清点：能补后端时序的（交易订单、积分流水）
补出 `bucket=day` 序列并改用可溯源统计卡；其余当前快照计数改为普通事实行。

## What Changes

1. **通用 `ChartStatCard`**（`apps/web/src/components/blocks/stat-card-chart.tsx`）：从 SMS 专用泛化为
   系列定义（`series`）＋列定义（`columns`）驱动的通用组件，新增 `buildStatWindow`（连续 UTC 日窗口
   补零）；SMS 样例的导出、文案、aria 与行为保持不变（`buildUsageSeriesWindow`/`usagePointsFromSeries`/
   `usageSeriesWindowFromEndpoints`/`UsageSeriesChart`/`UsageSeriesTable` 作为 SMS 适配层保留）。
2. **后端·交易订单时序**：新增 `GET /api/pay/stats/orders`（OperationID `pay-orders-stats`，CLI
   `hive pay stats`）：`bucket=day` + `from`/`to`（RFC3339，`to` 不含）返回
   `summary{created,confirmed,unpaid,disputed}` 与 `series[{day,created,confirmed,unpaid,disputed}]`
   （UTC 日、空桶省略、升序；`created=confirmed+unpaid+disputed`；桶求和恒等于同窗口 `summary`，
   同一 repeatable-read 只读快照）；权限/可见性同交易订单列表（全局视图含全部订单，否则仅 owner 与
   被分配应用）；非法 `bucket`/时间或 `from>to` 返回 400。
3. **后端·积分流时序**：`GET /api/apps/points/stats` 增可选 `bucket=day` + `from`/`to`：响应新增
   `series[{day,count,inflowCents,outflowCents}]`（`points_ledger` 按 UTC 日分桶）与
   `rangeSummary{count,inflowCents,outflowCents}`（同查询桶求和派生、恒等；空窗口 `series: []`；仅管理员）。
   既有账户/绑定/总量/累计/流水数字段不变（不复活零存储已删的 trade 字段）。
4. **CLI**：新增 `hive pay stats --bucket day --from --to`（table 汇总 + `DAY` 行
   `DAY/CREATED/CONFIRMED/UNPAID/DISPUTED`）；`hive points stats` 支持同组参数（table 追加
   `DAY/COUNT/INFLOW-CENTS/OUTFLOW-CENTS` 行）；json 透出完整 `series`/`rangeSummary`/`summary`。
   OpenAPI 重新 emit、`hive gen` 更新生成表、`cli_operations.go` 登记新操作。
5. **Web·可溯源统计卡**：
   - `/pay` 总览新增「近 7 天订单」统计卡（近 7 天 UTC 窗口；已确认 success / 待支付 brand / 争议 danger
     堆叠迷你柱；点击展开只读详情图表 + 按天明细：日期/新增/已确认/待支付/争议；无 `series` 或接口
     失败不渲染卡片，仅行内提示）。
   - `/apps/points` 新增「近 7 天积分流水」统计卡（转入 success / 转出 brand 堆叠迷你柱；详情按天表：
     日期/笔数/转入/转出；数据来自 `stats?bucket=day` 的 `rangeSummary`+`series`）。
6. **Web·快照计数改普通事实行（不再是大字 KPI 卡）**：
   - `/` 总览「关键指标」：隧道/生效隧道/组织成员/API 令牌 改为事实行（含加载骨架、取数失败就地重试）。
   - `/pay` 总览四张计数卡改为事实链接行（交易应用→`/pay/apps`、交易渠道→`/pay/channels`、
     待支付订单→`/pay/orders?status=UNPAID`、终止的通知投递→`/pay/notifications?status=dead`，
     跳转目标保持不变）；`/pay/system` 汇总计数改普通事实行。
   - `/apps/points` 六项快照统计（账户数/已绑定/积分总量/累计转入/累计转出/流水数）改普通事实行。
   - `/tunnels` 带宽池四张 `PoolCard`（总额度/固定预留/弹性池/TURN 预留）改普通事实行（池条与
     「调整 TURN 预留」流程不变）。
   - `/apps/skills?view=inbox` 三张 `MetricCard`（待发布/待处理反馈/缺口）改普通事实行，并把
     「30 天缺口」更正为「近 7 天缺口」（与实际 `AdminMiss(7,20)` 窗口一致）。
   - `/apps/token-api` 启用概览：去掉大字 KPI 数字，改为入口标题/说明 + 当前快照事实小字
     （有效数/在线设备/席位），点击切换 Tab 不变。
7. **设计文档**：`design/hive-cloud/README.md` §5b 更新为全站推广清单与各页数据来源。
8. **规格**：`console-ux`（REMOVED SMS 样板 + ADDED 全站推广）、`pay-platform`（MODIFIED 子导航
   Scenario + REMOVED/MODIFIED 指标卡 + ADDED 订单时序与统计卡）、`tunnel-ui`/`token-api`（ADDED
   快照事实非统计卡）、新能力 `points-admin`（ADDED 积分统计时序与页面事实/统计卡）、`cli-parity`
   （ADDED 统计 bucket 的 CLI 投影）。

## Impact

- 服务端：新增 `server/internal/pay/stats.go` 与 `server/internal/httpapi/pay_stats.go`；
  修改 `server/internal/httpapi/apps_points_admin.go`（零存储通讯契约 §2 的积分管理 API 文件）；`server/api/openapi.json` 重新 emit。
- CLI：`cli/internal/cmd/pay.go`（新 `stats` 子命令）、`cli/internal/cmd/points.go`（`stats` 参数与
  DAY 行）、`server/internal/httpapi/cli_operations.go`、`cli/internal/cmd/operations_generated.go`（gen）。
- Web：`apps/web/src/components/blocks/stat-card-chart.tsx`（通用化）、`lib/pay-api.ts`、
  `routes/pay/pay-hooks.ts`、`routes/pay/overview-page.tsx`、`routes/pay/system-page.tsx`、
  `routes/pay/pay-test-fixtures.ts`、`routes/apps/points-manage-page.tsx`、`routes/apps/points/points-hooks.ts`、
  `lib/api.ts`、`routes/dashboard-page.tsx`、`routes/tunnels/tunnel-quota-band.tsx`、
  `routes/apps/skills/skills-inbox.tsx`、`routes/apps/skills/skills-shared.tsx`、
  `routes/apps/token-api/token-api-overview.tsx`、`routes/sms-page.tsx` 及对应单测。
- 设计：`design/hive-cloud/README.md`。
- 数据：只读聚合查询，无新表、无迁移。

## Non-Goals

- 不做任意时间粒度（仅 `day`）、历史回填或多窗口切换。
- 不改 SMS 样板的行为/文案/aria 与既有 `series` 口径。
- 不为没有统计卡的页面（审计/联系线索侧栏计数/邮箱配额/组织席位等）新造统计卡。
- 不动价格/计费口径（统计只做条数/笔数/积分流水计量）。
- 不复活零存储通讯已删除的 trade 表/字段（`pendingIntents`/`ordersPaid`/`ordersDelivered` 等）；积分管理 API
  沿用零存储契约（`apps_points_admin.go` 6 字段统计 + `points_ledger` 流水表），只在其上追加 `bucket=day` 序列。
