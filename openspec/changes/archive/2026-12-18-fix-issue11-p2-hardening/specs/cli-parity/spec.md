## ADDED Requirements

### Requirement: CLI 操作投影必须能解析到真实命令

任何 OpenAPI operation 声明 `x-hive-name` 时，该命令路径 MUST 能在 Hive CLI Cobra 命令树中解析。只由官网页面或外部桌面客户端调用的操作 MUST 显式标记为对应的非 CLI audience 并说明原因，不能保留一个实际不存在的 CLI 命令名。生成表与契约的漂移门 MUST 将失配报告为失败。

#### Scenario: 投影命令尚未实现

- **WHEN** OpenAPI operation 声明 `hive contact list`，但 CLI 命令树不包含此命令
- **THEN** parity 测试失败；实现命令或将 operation 改为有理由的非 CLI audience 后才通过

#### Scenario: Dive 桌面设备 API 不伪装成 Hive CLI

- **WHEN** Dive 桌面端专属设备协议不提供 Hive CLI 子命令
- **THEN** OpenAPI 明确记录该外部客户端 audience 和访问原因，生成的 Hive CLI 命令表不包含虚构命令
