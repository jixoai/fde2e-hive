# hive-cli Specification

## MODIFIED Requirements

### Requirement: 生成命令族与命令映射

CLI SHALL 依据操作目录生成资源命令族：`hive accounts me|sub create|sub list`、
`hive capabilities list`、`hive domains options|create|list|release <id>`、
`hive tunnels options|create|list|show <id>|revoke <id>`、`hive turn credentials get`、
`hive tokens create|list|revoke <id>`、
`hive invite-registrations list|create|revoke`、
`hive admin accounts|capabilities|settings`。
path 末段参数 SHALL 生成为位置参数，其余 path 参数 SHALL 生成为必填 `--flag`；
每条命令 MUST 映射到目录中恰好一个 HTTP 操作。

#### Scenario: 命令到操作一一映射

- **WHEN** 检查任一生成命令的元数据
- **THEN** 其 method/path/参数名与操作目录条目逐字一致（快照断言）
