# hive-cli Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 生成命令族与命令映射

CLI SHALL 依据操作目录生成资源命令族，账号类命令 MUST 统一收敛到 `hive accounts …` 模块化子命令：
`hive accounts list|show|create|reset-password|set-status|set-role`（保留语义，支持 `--realm internal|external` 与 `--org <id>` 筛选；`create` 删除 `--kind personal|sub` 与 `--parent`，新增 `--realm internal|external` 与 `--actor-kind human|agent`；`show` 对应 `GET /api/admin/accounts/{id}`；`set-role` 仅 internal human 可设 admin）、
`hive accounts grants get|grant|revoke|set`（原能力分配/授予）、
`hive accounts templates list|show|create|update|delete|apply|batch-apply`（权限模板）、
`hive accounts apps list|show|set-status|beta-add|beta-remove`（应用目录与发布状态）、
`hive accounts customers list|show|convert-lead`（客户管理）、
`hive accounts orgs list|show|create|set-status|members list|create|remove|role|invitations list|create|revoke|grants grant|revoke|apply-template`（组织/成员/角色/席位/组织授权/组织邀请）。
MUST NOT 新增 `hive employee`/`hive customer` 顶层命令；`hive subaccounts` 顶层命令与 `hive accounts capabilities|grant|revoke-capability|set-capabilities` 按 Alpha 零兼容直接删除、不保留别名，迁移规则 SHALL 为：
- `hive accounts capabilities <id>` → `hive accounts grants get <id>`
- `hive accounts grant <id> --capability <slug>` / `hive accounts revoke-capability <id> <slug>` / `hive accounts set-capabilities <id>` → `hive accounts grants grant|revoke|set <id>`
- `hive subaccounts list` / `hive subaccounts create` → `hive accounts orgs members list [--org <id>]` / `hive accounts orgs members create <orgId>`（`/api/accounts/sub` 收敛到 org members API）
- `hive dive …` / `hive chat …` / `hive token-api …` 保留现有命令，属产品应用命令（受应用发布状态约束）。
其余既有命令族（`hive tunnels …`、`hive tokens …`、`hive invite-registrations …`、`hive capabilities catalog`、`hive settings get|set`、`hive audit list`）保持既有命令名。
路径末段（`{id}` 类）参数 SHALL 生成为位置参数，其余 path 参数 SHALL 生成为必填 `--flag`；查询筛选（`--realm`/`--org`）SHALL 生成为可选 `--flag`；每条命令 MUST 映射到目录中恰好一个 HTTP 操作。

#### Scenario: 命令到操作一一映射

- **WHEN** 检查任一生成命令的元数据
- **THEN** 其 method/path/参数名与操作目录条目逐字一致（快照断言）

#### Scenario: 命令到操作一一映射（账号模块）

- **WHEN** 检查 `hive accounts grants set`、`hive accounts orgs members create`、`hive accounts templates apply` 等生成命令的元数据
- **THEN** 每条命令映射到操作目录中恰好一个 HTTP 操作（method/path 逐字一致，路径参数转为位置参数或必填 flag），`hive spec check`、`hive gen --check` 与 `lint:cli` 全绿

#### Scenario: 账号命令模块化

- **WHEN** 用户查看 `hive accounts --help`
- **THEN** 顶层可见 list/show/create/reset-password/set-status 与 grants/templates/apps/customers/orgs 子命令组；不存在 `hive employee`、`hive customer`、`hive subaccounts` 顶层命令

#### Scenario: 旧命令 Alpha 零兼容迁移

- **WHEN** 执行 `hive accounts capabilities <id>`、`hive accounts grant <id>`、`hive accounts set-capabilities <id>` 或 `hive subaccounts list`
- **THEN** 命令按 unknown command 拒绝（退出码 2），不提供兼容别名，stderr 指引新命令（如 `hive accounts grants get <id>`、`hive accounts orgs members list`）；README 迁移表逐条列明旧→新映射

#### Scenario: 账号列表按 realm/org 筛选

- **WHEN** 执行 `hive accounts list --realm external --org <orgId>`
- **THEN** 请求携带对应查询参数，返回仅属于该 realm 与组织的账号；响应含 `items,page,pageSize,total` 时状态行照常上屏


### Requirement: 访问控制与一次性凭证回显

audience=admin 的命令 MUST 由后端既有强制（非 admin 403、external 账号一律 403），CLI MUST 原样透出错误码与 hint，MUST NOT 本地越权放行。账号模块的 admin 命令（`hive accounts` 下对全站账号/客户/组织/模板/应用的治理操作）MUST 要求 internal admin 会话；组织成员自助命令（`hive accounts orgs members list|create` 由组织 owner/admin 调用时）MUST 由后端按组织角色校验，CLI 不预判。创建类命令产生的一次性明文（初始密码/API 令牌/邀请凭证）SHALL 仅出现在该次响应中，后续 list/show MUST NOT 含明文。

#### Scenario: 非 admin 触达管理命令

- **WHEN** 非 admin 凭据执行 `hive accounts list`
- **THEN** 退出码 1，stderr 错误块含后端 `[code]`（403）与权限指路 hint，stdout 为空

#### Scenario: external 账号触达账号管理命令

- **WHEN** external 客户凭据执行 `hive accounts templates list` 或 `hive accounts orgs create`
- **THEN** 退出码 1，stderr 错误块含 403 与权限指路，stdout 为空；不产生任何写操作

#### Scenario: 一次性令牌回显唯一

- **WHEN** `hive tunnels create` 或 `hive tokens create` 成功
- **THEN** 明文令牌仅出现在该次响应中；随后 `list`/`show` 的输出 MUST NOT 含明文

## ADDED Requirements

### Requirement: CLI 登录 origin 与账密流

`hive auth login` 的浏览器授权页与换票端点 MUST 走统一登录中心 `ACCOUNTS_ORIGIN`（默认
`https://accounts.fde2e.com`，可 env/flag 覆盖）：打开 `<ACCOUNTS_ORIGIN>/cli/authorize`，
交换 `POST <ACCOUNTS_ORIGIN>/api/cli/token`；换取 PAT 后所有 API 请求仍以 `origin`（默认
`https://hive.fde2e.com`）携带 `Authorization: Bearer`，不依赖跨域 cookie；`hive oauth
consents list` 走 hive host 的 `GET /api/oauth/consents`。交付二进制为 Go `cli/`。

#### Scenario: 授权页指向 accounts 域

- **WHEN** 未登录用户运行 `hive auth login` 且未覆盖 origin
- **THEN** 浏览器打开 `https://accounts.fde2e.com/cli/authorize?...`，回调换票请求发往 accounts 域
  `/api/cli/token`，后续管理命令请求发往 hive 域并携带 Bearer PAT

#### Scenario: hive 域不再提供密码登录

- **WHEN** 对 `https://hive.fde2e.com` 发起 `POST /api/auth/login` 或打开 `/login`
- **THEN** 返回 404/405（或 302 到 accounts 登录），不接受密码直输
