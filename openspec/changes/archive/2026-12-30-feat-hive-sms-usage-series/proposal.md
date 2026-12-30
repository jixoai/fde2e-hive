# Proposal: feat-hive-sms-usage-series

## Why

新前端规范 `fde2e-frontend-standards/references/stats-cards.md`（Owner 2026-12-30）要求：
任何统计卡片必须有**可溯源的后端历史时序**（按桶聚合），卡内给迷你图、点击展开明细；
后端给不出时序就不做统计卡。SMS 页「近 7 天发送」「已送达率」两卡目前只拿到汇总数字
（`GET /api/sms/usage` 无时间桶），无法画 7 天迷你柱状图，也没有下钻明细——按新规范要么补后端
时序，要么撤掉卡片。本 change 选择补后端：`sms_usage_events` 已是 append-only 事件表
（`created_at`、`outcome`、`segments`、`message_id`），在既有 usage 接口上增加按天分桶序列，
并让控制台统计卡用官方 Chart（Recharts）渲染迷你图 + 点击展开详情。

## What Changes

1. **`GET /api/sms/usage` 增加 `bucket=day` 参数**（可选；省略时保持现有汇总 + 明细响应）。
   带 `bucket=day` 时响应新增 `series`：按 UTC 日分桶的数组（`day` 为 `YYYY-MM-DD`），
   每桶含 `total/sent/delivered/failed/deliveryFailed/segments`。每条消息在窗口内**只归属一个桶**——
   窗口内最早事件的 UTC 日（通常即发送日），桶内按该消息窗口内最新 outcome 归类（与 `summary`
   的 latest-event 语义同口径）；因此各桶各字段求和**恒等于**同窗口 `summary` 对应字段。
   **空桶不返回**（不伪造 0 点），数组按 `day` 升序。`from`/`to` 仍是 RFC3339 且 `to` 不含。
   非法 `bucket` 值返回 400。
2. **Store**：`Store.UsageSeries(ctx, groupIDs, from, to)` 返回 `[]UsageDayBucket`（与 `Usage`
   共用 where 子句与 latest-event 语义）；无 series 查询时不执行。`Usage` 保持不变。
3. **CLI**：`hive sms usage --bucket day` 传参并在 table 输出中追加按天行（`DAY` 表头），
   json 模式自动透出 `series`；OpenAPI 重新 emit，生成表无漂移。
4. **Web `/sms` 统计卡**（按新规范）：
   - 移除「启用通道」「待审核」两张 KPI 卡（当前快照计数，无历史序列 → 改为频道切换器旁的
     普通事实行/标签，不做卡片）。
   - 「近 7 天发送」与「已送达率」合并为**一张可点击的统计卡**（`ChartStatCard`）：大字汇总 +
     7 天迷你柱状图（stacked: delivered=success 色，failed+deliveryFailed=danger 色；或
     按天 total 用 brand 色——取 delivered/failed 堆叠，传达「送达 vs 失败」），
     卡片是 `<button>`，点击打开 `Dialog`：完整 7 天堆叠柱状图（坐标轴/图例/数值）
     + 按天明细表（日期/发送/已送达/失败/分段），只读；`DialogTitle` 写明「近 7 天发送」。
   - 数据全部来自 `/api/sms/usage?bucket=day&from=...`，前端不自行聚合；无 `series` 字段时
     （旧后端）不渲染统计卡（降级为普通事实行，待新接口上线）。
   - 新增组件 `apps/web/src/components/blocks/stat-card-chart.tsx`（通用：`title`、`value`、
     `sub`、`series`、`renderDetail`），使用 shadcn 官方 `Chart`（`shadcn add chart` →
     `components/ui/chart.tsx` + recharts）与 `Dialog`/`Card`/`Table`，遵守设计圣杯
     （直线与方形标记、孤立点保留、无装饰性光效、语义令牌色）。
   - 用量 tab 的 4 个 `StatTile` 属于当前窗口汇总（含 series 图表）：用量 tab 展示
     `UsageSeriesChart`（完整 7 天/窗口按天图）与现有明细表 + 送达构成 meter。
5. **设计稿**：`design/hive-cloud/sms.html` 按新规范重设计统计区（去两张快照卡；合并一张
   「近 7 天发送」统计卡含 7 天迷你柱状图；点击打开详情 Dialog），更新
   `design/hive-cloud/README.md`、`brief.md`（数据来源映射：`sms_usage_events` 按天聚合）。
6. **测试**：store 单测/HTTP 集成（按天分桶、空桶省略、`series` 求和 == `summary`、
   `bucket` 非法 400、权限同 usage）；CLI 参数与输出；web 单测（统计卡渲染迷你图 SVG/柱、
   点击开 Dialog 显示 7 天明细、无 series 不渲染卡片、快照计数不再是卡片）。

## Impact

- 服务端：`server/internal/sms/store.go`、`server/internal/httpapi/sms.go`、OpenAPI
  `server/api/openapi.json`、`server/internal/httpapi/cli_operations.go`（描述更新）。
- CLI：`cli/internal/cmd/sms.go`、`cli/internal/cmd/operations_generated.go`（重新 gen）。
- Web：`apps/web/package.json`（+recharts）、`apps/web/src/components/ui/chart.tsx`（shadcn 官方）、
  新增 `components/blocks/stat-card-chart.tsx`、`routes/sms-page.tsx`、`lib/sms-api.ts`、
  `lib/sms-hooks.ts`、测试。
- 设计：`design/hive-cloud/sms.html`、`README.md`、`brief.md`、截图。

## Non-Goals

- 不把统计时序推广到全项目其它页面（Owner：先把 SMS 打磨确认，再推广）。
- 不做任意时间粒度（week/month）与历史回填；`bucket` 仅 `day`。
- 不改变既有 `Usage` 汇总语义与价格禁令。
