# cli-parity Specification (delta: feat-hive-stats-rollout)

## ADDED Requirements

### Requirement: 统计 bucket 参数的 CLI 投影

`hive pay stats` SHALL 调用 `GET /api/pay/stats/orders`（`--bucket day --from --to` 透传，table 输出
汇总行与 `DAY/CREATED/CONFIRMED/UNPAID/DISPUTED` 按天行，json 透出 `summary`+`series`）；`hive points stats`
SHALL 支持 `--bucket day --from --to`（table 追加 `DAY/COUNT/INFLOW-CENTS/OUTFLOW-CENTS` 行，json 透出
`series`/`rangeSummary`）。OpenAPI 生成表与 CLI 覆盖测试 MUST 保持一致（`hive gen --check`、`spec lint-cli` 绿）。

#### Scenario: CLI 按天序列输出
- WHEN 运行 `hive pay stats --bucket day --from <RFC3339> --to <RFC3339>` 或 `hive points stats --bucket day`
- THEN 请求路径分别带 `bucket=day` 与时间参数；table 输出含 `DAY` 表头与按天行，json 保留 `series` 数组。
