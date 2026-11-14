# hive-cli（delta）: 命令路径与列表输出契约对表

## ADDED Requirements

### Requirement: 命令路径与文档一致

CLI 文档（README 迁移表/覆盖矩阵）中出现的命令路径 MUST 与实际可执行路径一致；
集成级测试 SHALL 对每个文档化路径做一次「命令可解析 + 端点在覆盖表」的冒烟断言。
`set-turn` SHALL 位于 `hive endpoints set-turn`（与 `PUT /api/endpoints/bandwidth` 的覆盖映射一致）。

#### Scenario: 文档化路径可执行

- **WHEN** 按 README 执行 `hive endpoints set-turn --kbps <n> --yes`
- **THEN** 命令被解析并发出 `PUT /api/endpoints/bandwidth`（不再出现 unknown flag）

### Requirement: 列表 total 上屏只含契约字段

列表命令在人读（stderr 状态行）中报告 `total=` 等分页字段时，MUST 只输出服务端契约
响应里实际存在的字段；契约不含 `page/pageSize` 的列表 MUST NOT 伪造零值字段。

#### Scenario: tokens 列表不上屏伪分页

- **WHEN** 执行 `hive tokens list`（契约响应为 `items,total`）
- **THEN** 状态行只含 `total=`，不含 `page=0 pageSize=0`

#### Scenario: 分页列表照常上屏

- **WHEN** 执行 `hive accounts list`（契约响应含 `items,page,pageSize,total`）
- **THEN** 状态行含 `total= page= pageSize=` 三个真实字段
