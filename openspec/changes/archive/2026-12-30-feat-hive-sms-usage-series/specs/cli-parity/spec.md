# cli-parity Specification (delta: feat-hive-sms-usage-series)

## ADDED Requirements

### Requirement: sms usage 投影 bucket 参数

`hive sms usage` SHALL 支持 `--bucket day`，以 `GET /api/sms/usage?bucket=day` 透传；table 输出在汇总后
追加按天行（`DAY` 列：日期/发送/已送达/失败/分段），json 模式透出完整 `series`。OpenAPI 生成表与
CLI 覆盖测试 MUST 保持一致（`hive gen --check`、`spec lint-cli` 绿）。

#### Scenario: CLI 按天序列输出
- WHEN 运行 `hive sms usage --group-id g-1 --bucket day --from <RFC3339>`
- THEN 请求路径带 `bucket=day` 与 `from`；table 输出含 `DAY` 表头与按天行，json 输出保留 `series` 数组。
