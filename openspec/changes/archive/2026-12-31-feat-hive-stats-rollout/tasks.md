# Tasks

- [x] 1.1 通用 `ChartStatCard`：`stat-card-chart.tsx` 泛化为 series/columns 驱动（`buildStatWindow` + 通用图表/迷你图/表），SMS 导出与行为保持不变；单测覆盖通用窗口（undefined/空 series/窗口外桶）、单序列 spec 与列定义（含缺字段回 0）及 `USAGE_SPEC` 映射。
- [x] 1.2 后端 `GET /api/pay/stats/orders`（`server/internal/pay/stats.go` + `httpapi/pay_stats.go`）：`bucket=day`+`from`/`to`，`summary`+`series{day,created,confirmed,unpaid,disputed}`（UTC 日、空桶省略、升序、求和一致、repeatable-read 单快照、可见范围同订单列表）；非法参数 400；HTTP 测试 + `cli_operations.go` + OpenAPI emit。
- [x] 1.3 后端 `GET /api/apps/points/stats` 增 `bucket=day`+`from`/`to`：`series{day,count,inflowCents,outflowCents}`+`rangeSummary`（同快照、空桶省略、非法 400、仅管理员）；HTTP 测试。
- [x] 1.4 CLI：`hive pay stats` 新命令（`--bucket/--from/--to`，table 汇总+DAY 行）；`hive points stats` 加 `--bucket/--from/--to`（DAY 行）；`hive gen`、`cli_operations.go`、CLI 单测、`hive spec lint-cli`。
- [x] 2.1 Web `/pay`：总览加「近 7 天订单」统计卡（`usePayOrderStats` + `pay-api`）；四张计数卡改事实链接行（href 不变）；`/pay/system` 汇总改事实行；fixtures/测试（`pay-nav`/`pay-notifications-system`）。
- [x] 2.2 Web `/apps/points`：加「近 7 天积分流水」统计卡（页面内联 `buildStatWindow`）；六张 `StatCard` 改事实行；`api.ts`/`points-hooks`/测试。
- [x] 2.3 Web 快照计数改事实行：`/` 关键指标（事实行+错误重试）、`/tunnels` 带宽池四项（事实行）、`/apps/skills?view=inbox` 三块（事实行 + 「近 7 天缺口」文案）、`/apps/token-api` 启用概览（去大字 KPI，事实小字）；各页测试更新。
- [x] 2.4 Web 统计卡三处（`/sms` 回归、`/pay`、`/apps/points`）单测：迷你图 aria、点击详情对话框图表+按天表、无 `series`/接口失败不渲染卡片、快照计数非卡片；`typecheck`/`build`/`vp lint`（改动文件 0 诊断）。
- [x] 3.1 设计文档 `design/hive-cloud/README.md` §5b 更新全站推广清单与数据来源。
- [x] 3.2 `openspec validate feat-hive-stats-rollout --strict`；全量 `openspec validate --specs` 与基线一致（50/50 通过，0 新增 warning）；`go test ./internal/pay ./internal/httpapi`（含新测试）+ `go vet`；`gofmt`。
- [x] 4.1 独立子代理对抗复核 → P0/P1 清零 → 合并 squash 到 main → 部署 `deploy-go.sh` → 生产验证（新接口 200、页面资产含统计卡/事实行、无回归）→ 归档 change。
