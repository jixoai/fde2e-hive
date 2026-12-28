# hive-cli Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 生成命令族与命令映射

CLI SHALL 依据操作目录生成资源命令族并统一收敛到功能模块命名：账号类命令 MUST 归入
`hive accounts …` 顶层命令（例如 `hive accounts list|show|create|reset-password|set-status`、
`hive accounts grants …`（原能力分配）、`hive accounts templates …`、`hive accounts apps …`、
`hive accounts customers …`、`hive accounts subaccounts …`）；MUST NOT 新增 `hive employee`/`hive customer` 顶层分组；
旧顶层 `subaccounts` 与 `accounts capabilities/grant/revoke-capability/set-capabilities` 必须给出逐条旧→新迁移表（见 tasks）。
path 末段参数 SHALL 生成为位置参数，其余 path 参数 SHALL 生成为必填 `--flag`；
每条命令 MUST 映射到目录中恰好一个 HTTP 操作。

#### Scenario: 命令到操作一一映射

- **WHEN** 检查任一生成命令的元数据
- **THEN** 其 method/path/参数名与操作目录条目逐字一致（快照断言）

#### Scenario: 账号命令模块化

- **WHEN** 用户查看 `hive accounts --help`
- **THEN** 可见 list/show/create/status/grants/templates/apps/customers/subaccounts 等子命令，不存在 `hive employee` 或 `hive customer` 顶层命令，迁移表中的旧命令按 Alpha 零兼容不再提供别名

### Requirement: 访问控制与一次性凭证回显

audience=admin 的命令 MUST 由后端既有强制（非 admin 403），CLI MUST 原样透出错误码与
hint，MUST NOT 本地越权放行。创建类命令产生的一次性明文令牌 SHALL 仅出现在该次响应中，
后续 list/show MUST NOT 含明文。

#### Scenario: 非 admin 触达管理命令

- **WHEN** 非 admin 凭据执行 `hive accounts list`
- **THEN** 退出码 1，stderr 错误块含后端 `[code]`（403）与权限指路 hint，stdout 为空

#### Scenario: 一次性令牌回显唯一

- **WHEN** `hive tunnels create` 或 `hive tokens create` 成功
- **THEN** 明文令牌仅出现在该次响应中；随后 `list`/`show` 的输出 MUST NOT 含明文
