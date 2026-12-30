# sms-service Specification (delta: feat-hive-sms-usage-series)

## ADDED Requirements

### Requirement: 用量的按天分桶时序

`GET /api/sms/usage` SHALL 支持可选查询参数 `bucket=day`，返回与汇总同口径的按 UTC 日分桶序列
`series`，供控制台统计卡渲染迷你图与下钻明细。序列 MUST 由 `sms_usage_events` append-only 事件表
按 `date_trunc('day', created_at AT TIME ZONE 'UTC')` 聚合；每条消息（`COALESCE(message_id::text, id::text)`）
在窗口内 MUST 只归属一个桶：窗口内**最早事件**的 UTC 日（通常即发送日），outcome 与分段取该消息窗口内
**最新事件**（与汇总 `latest_events` 的 `ORDER BY created_at DESC, id DESC` 同口径，并列按 id 决胜）；
因此各桶求和 MUST 恒等于同窗口 `summary`。空桶 MUST 省略（不伪造 0 点），数组按 `day` 升序，`day` 为 `YYYY-MM-DD`。

#### Scenario: 按天序列与汇总一致
- GIVEN 某分组窗口内有 3 条消息（2 条当日送达、1 条次日失败）以及 1 条跨天消息（首日发送、次日送达）
- WHEN 调用 `GET /api/sms/usage?groupId={id}&bucket=day&from=...&to=...`
- THEN 响应 `series` 含 2 个桶（有数据的两天）：跨天消息归属首日桶且按最终结果 delivered 归类；各桶 `total/sent/delivered/failed/deliveryFailed/segments` 之和等于同窗口 `summary` 对应字段；无数据的日子不出现在 `series` 中。

#### Scenario: 无 bucket 参数保持原响应
- WHEN 调用 `GET /api/sms/usage` 未带 `bucket`
- THEN 响应不含 `series` 字段（或为空），`summary` 与 `items` 语义不变。

#### Scenario: 非法 bucket 与权限
- WHEN `bucket` 不是 `day`，或调用方无该分组读取权限
- THEN 分别返回 400 `E_VALIDATION` 与 403（同现有 usage 权限）；`bucket=day` 时 `from`/`to` 校验同现有 RFC3339 规则。

#### Scenario: 序列不含价格且不泄露明文
- WHEN 调用 `bucket=day`
- THEN 响应不出现 price/amount/cost/cents 字段，也不含号码/正文/参数等明文（仅聚合计数与分段）。

## MODIFIED Requirements

### Requirement: 发送记录状态筛选口径

`GET /api/sms/messages?status=failed` SHALL 同时匹配 `failed` 与 `delivery_failed`（与 KPI/用量的「失败」＝`failed + deliveryFailed` 同口径）；其余状态值（`sent`/`delivered`/`delivery_failed`）保持精确匹配。CLI `hive sms messages list --status` 与 OpenAPI 描述 MUST 同步该语义。

#### Scenario: 失败筛选覆盖送达失败
- GIVEN 分组内有一条 `failed` 记录、一条 `delivery_failed` 记录与一条 `delivered` 记录
- WHEN 调用 `GET /api/sms/messages?groupId={id}&status=failed`
- THEN 返回 `failed` 与 `delivery_failed` 两条，不含 `delivered`；`status=delivery_failed` 仍只返回送达失败那一条。
