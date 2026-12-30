# console-ux Specification (delta: feat-hive-sms-usage-series)

## ADDED Requirements

### Requirement: 统计卡片必须可溯源（SMS 样板）

按 `fde2e-frontend-standards/references/stats-cards.md`：统计卡片/KPI 卡 MUST 对应后端历史时序
（按桶聚合），卡内嵌只读迷你图，点击整卡展开只读详细图表与按天明细；无历史时序不做统计卡；
当前快照计数（如「启用通道 1 / 2」「待审核 2」）MUST NOT 做成统计卡，改用普通事实行/标签。
`/sms` 作为首个样板实现，Owner 确认后再推广到全项目统计界面。

#### Scenario: 近 7 天发送统计卡
- GIVEN 后端 `GET /api/sms/usage?bucket=day` 返回 7 天序列
- WHEN 打开 `/sms` 频道
- THEN 显示一张「近 7 天发送」统计卡（汇总数字 + 7 天迷你柱状图，送达/失败按语义色堆叠），
  点击整卡打开详情对话框（完整 7 天图表 + 按天明细：日期/发送/已送达/失败/分段，只读）；
  关闭后回到原频道页。

#### Scenario: 无历史时序不渲染统计卡
- GIVEN 后端未返回 `series` 字段（旧接口），或统计接口失败
- WHEN 渲染 `/sms` 频道
- THEN 不渲染统计卡（也不显示 ⊘ 占位图；接口失败时仅一行非卡片提示「近 7 天发送暂时无法加载」），页面其余功能可用。

#### Scenario: 窗口边界与连续日期
- WHEN 渲染统计卡与用量 tab 的按天图/表
- THEN 请求 `from` 与 7 日窗口终点（`windowEnd`）取自同一挂载时刻，汇总合计恒等于 7 根柱子之和；
  用量按天图/表按 series 最小~最大 UTC 日补 0 高度点，坐标轴不跳过无数据日期；迷你图不产生可聚焦/可交互子节点（关闭图表 accessibilityLayer，卡片按钮承担唯一交互语义）。

#### Scenario: 快照计数不当统计卡
- WHEN 渲染 `/sms` 频道页头
- THEN 启用通道数与待审核数作为频道切换器旁的普通事实行/标签呈现，不再使用统计卡片形态。
