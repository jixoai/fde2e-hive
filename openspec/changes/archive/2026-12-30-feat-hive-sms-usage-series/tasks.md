# Tasks

- [x] 1.1 `sms.Store` 新增 `UsageSeries(ctx, groupIDs, from, to) ([]UsageDayBucket, error)`：每条消息按窗口内最早事件的 UTC 日归入唯一桶（通常为发送日）、按窗口内最新 outcome/segments 归类（与 `Usage` latest-event 同口径，并列按 id），空桶省略、按天升序，各桶求和恒等于 `Usage` summary；类型 `UsageDayBucket{Day, Total, Sent, Delivered, Failed, DeliveryFailed, Segments}`。
- [x] 1.2 HTTP `GET /api/sms/usage` 增加 `bucket` query（仅 `day`，非法 400 `E_VALIDATION`）；`bucket=day` 时响应加 `series`，各桶求和 == `summary`；OpenAPI 重新 emit（`hive spec emit`）；`cli_operations.go` 描述同步。
- [x] 1.3 Store/HTTP 测试：按天分桶（跨天消息、同消息多次 outcome 取桶内最新）、空桶省略、`series` 求和 == `summary`、非法 bucket 400、权限/分组隔离、无价格/明文；`go test ./internal/sms ./internal/httpapi` 绿。
- [x] 1.4 CLI：`hive sms usage --bucket day` 传参；table 追加 `DAY/发送/已送达/失败/分段` 行；`cd cli && go run . gen` 更新生成表；CLI 测试补 `--bucket` 断言；`hive gen --check`、`hive spec lint-cli` 绿。
- [x] 2.1 shadcn 官方 `chart` 收编：`apps/web` 加 `recharts` 依赖，`shadcn add chart` 生成 `components/ui/chart.tsx`（不手改官方件）。
- [x] 2.2 新增 `apps/web/src/components/blocks/stat-card-chart.tsx`：可点击统计卡（汇总 + 迷你图）+ 详情 Dialog（完整图表 + 按天明细表），用官方 `Chart`/`Card`/`Dialog`/`Table` 与语义令牌；数据只从后端 series 渲染；无 series 不渲染卡片。
- [x] 2.3 `/sms` 接入：合并「近 7 天发送 / 已送达率」为一张 `ChartStatCard`（source `/api/sms/usage?bucket=day&from=7d`）；移除「启用通道」「待审核」两张快照 KPI 卡，改为频道切换器旁普通事实行；用量 tab 增按天图表。
- [x] 2.4 Web 测试：`sms-page.test.tsx` 断言统计卡迷你图存在、点击展开 Dialog 明细、无 `series` 不渲染卡、快照计数非卡片；`tsc --noEmit`、scoped `vp lint` 绿。
- [x] 1.5 复核 P1-4：`GET /api/sms/messages?status=failed` 同时包含 `failed` 与 `delivery_failed`（与 KPI/用量「失败」同口径）；HTTP 测试断言筛选/总数/精确状态；OpenAPI 与 CLI help 同步。
- [x] 3.1 设计稿：`design/hive-cloud/sms.html` 统计区按新规范重设计（去快照卡、一张统计卡含 7 天迷你柱状图、点击打开详情 Dialog）；README/brief 记录数据来源；重截截图。
- [x] 4.1 复核 P1-1：`series` 改指针字段（`bucket=day` 空窗口返回 `series: []`，无 bucket 仍无 series）；补 HTTP 空窗口测试；OpenAPI re-emit（V2 首轮复核后补齐）。
- [x] 4.2 复核 P1-2：`Store.UsageWithSeries` 在单个 repeatable-read 只读事务内读 summary+series（测试用注入钩子在两次查询间提交并发写入，断言不可见且求和一致）；HTTP 复用单快照。
- [x] 4.3 复核 P1-3：设计稿逐日 fixture 重生成——运营 `46/44/2/48`、营销 `12/11/1/14` 逐日合计恒等（含分段），迷你图/详情柱与按天表同源几何；营销详情汇总 `共 12 条`；README 数字/口径/截图计数修正。
- [x] 4.4 复核 P2：ChannelFacts pending/error 三态；统计接口失败改非卡片行内提示；kpiFrom 与 windowEnd 同 memo；用量 tab 按 min~max 补零连续窗口；筛选/对话断言按表格作用域与数值；accounts 入口 RamFieldLink 测试；迷你/详情图关闭 accessibilityLayer；设计稿补筛选空态；生产单卡容器对齐 `22rem`。
- [x] 3.2 通知 NSH-Solid-Glass 巡检会话（会话消息不可达 → SG issue #190）：新统计卡/迷你图/详情图组件形态与规范，供做原生实现。

## 审查门禁

- A 轴（规格/契约）：OpenAPI emit/check、lint-cli、`hive gen --check`、openapi 生成表无漂移。
- B 轴（安全/权限）：usage 权限/分组隔离、无价格字段、无明文。
- C 轴（体验/一致性）：统计卡只在有 series 时渲染、`series` 求和一致、设计圣稿与实现同标准。
- [x] 4.5 二轮 delta 复核 PASS 后的 P2 清零：README 迁移号 0049；verify 脚本覆盖卡片/详情 4 个汇总并做负向验证；KPI 请求带 `to`（与 `from` 同挂载时刻）并补 URL 断言；用量 tab 固定 366 日窗口且 `usageSeriesWindowFromEndpoints` 超限时从末端锚定。
