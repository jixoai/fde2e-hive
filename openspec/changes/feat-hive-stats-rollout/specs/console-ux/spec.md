# console-ux Specification (delta: feat-hive-stats-rollout)

## REMOVED Requirements

### Requirement: 统计卡片必须可溯源（SMS 样板）

(Reason: Owner 2026-12-30 规则已在 `/sms` 样板确认，现全域推广：规则不再以 SMS 为唯一范围。)
(Migration: 由「统计卡片必须可溯源（全站推广）」取代；SMS 样板行为与文案不变，仍作为场景示例。)

## ADDED Requirements

### Requirement: 统计卡片必须可溯源（全站推广）

按 `stats-cards.md`：Hive 全站统计卡片/KPI 卡 MUST 对应后端历史时序（UTC 日分桶），卡内嵌只读迷你图，
点击整卡展开只读详细图表与按天明细；无历史时序不做统计卡；当前快照计数 MUST NOT 做成大字统计卡，
改为普通事实行/标签/链接行。可溯源统计卡：`/sms` 近 7 天发送、`/pay` 近 7 天订单、`/apps/points`
近 7 天积分流水。

#### Scenario: 快照计数不当统计卡
- GIVEN 各页当前快照计数（隧道/成员/令牌、交易应用/渠道/待支付/终止通知、系统汇总、积分账户/已绑定/总量/交易数、带宽池四项、技能库收件箱三块、Token API 有效数与在线设备）
- WHEN 渲染 `/`、`/pay`、`/pay/system`、`/apps/points`、`/tunnels`、`/apps/skills?view=inbox`、`/apps/token-api`
- THEN 以普通事实行/标签/链接行呈现，不再使用大字 KPI 卡片；`/pay` 四行仍可点击跳转对应列表页，既有操作入口不变。

#### Scenario: 三处可溯源统计卡同规范
- WHEN 打开 `/sms`、`/pay`、`/apps/points`
- THEN 分别显示「近 7 天发送」「近 7 天订单」「近 7 天积分流水」：汇总数字 + 7 天迷你堆叠柱状图（语义令牌色），点击整卡打开只读详情对话框（完整 7 天图表 + 按天明细表）；后端无 `series` 时不渲染该卡（与 SMS 样板一致，不显示占位图）；接口失败时也不渲染该卡、仅给行内非卡片提示，页面其余功能可用。

#### Scenario: 迷你图不可聚焦
- WHEN 渲染任一统计卡
- THEN 迷你图不产生可聚焦/可交互子节点（关闭 accessibilityLayer），卡片按钮承担唯一交互语义；详情含完整坐标轴/图例/提示与按天明细。

#### Scenario: 7 日窗口边界一致
- WHEN 渲染 `/pay` 或 `/apps/points` 统计卡
- THEN `from`/`to` 与 7 日窗口终点取自同一挂载时刻（UTC 日）；汇总合计恒等于 7 根柱子之和；无数据日以 0 高度补齐坐标轴，不伪造数据点。
