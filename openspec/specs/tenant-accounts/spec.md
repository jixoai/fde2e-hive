# tenant-accounts Specification

## Purpose
TBD - created by archiving change tenant-domains-and-site-worker. Update Purpose after archive.

## Requirements

### Requirement: 子账号开通

系统 SHALL 支持为主账号开通子账号：子账号以 `kind='sub'`＋`parentAccountId` 归属父账号，
用户名规则与主账号完全一致（小写归一、`^[a-z0-9]{3,30}$`、保留字拒绝、不可改），
SHALL 使用一次性初始密码并强制首登改密。子账号 SHALL NOT 再开子账号（不嵌套）。

#### Scenario: 主账号给自己开子账号

- **WHEN** 已登录主账号（`kind='personal'`）提交合法用户名到 `POST /api/accounts/sub`
- **THEN** 子账号创建成功（`kind='sub'`、`parentAccountId`=主账号 id）、返回一次性初始密码、
  `mustChangePassword=true`，并写 `account.sub.create` 审计

#### Scenario: 越权与嵌套拒绝

- **WHEN** 非 admin 账号指定他人为父账号、或子账号尝试开通子账号
- **THEN** 返回 403/400，不建号，不产生审计成功事件

#### Scenario: 配置上限

- **WHEN** 父账号的子账号数量已达到 `SUB_ACCOUNT_LIMIT`
- **THEN** 开通被拒（409，响应含上限），不得因并发请求突破上限

### Requirement: 子账号列表与可见性

系统 SHALL 提供 `GET /api/accounts/sub`：管理员可查看全部子账号或按父账号过滤；
主账号只能查看自己的孩子；子账号 SHALL NOT 查看子账号列表。

#### Scenario: 可见范围

- **WHEN** 主账号请求子账号列表
- **THEN** 仅返回 `parentAccountId` 为自己的子账号，且响应含父账号用户名与配置上限

### Requirement: 能力继承与有效能力（can 语义）

系统 SHALL 区分「直接分配能力」与「有效能力」：主账号有效能力＝自身生效能力；子账号有效能力
＝父账号生效能力 ∪ 自身生效能力，同名能力以自身生效行为准（自身行过期则不覆盖父行）。
`GET /api/auth/me` SHALL 返回有效能力并标注是否继承；前端 SHALL 能以
`can(capability)`（有效能力集合查询）统一判断，不依赖账号类型分支。

#### Scenario: 子账号继承父能力

- **WHEN** 父账号被授予 `chat.basic`，子账号未被单独授予
- **THEN** 子账号 `/api/auth/me` 的 `capabilities` 含 `chat.basic` 且
  `inheritedFromParent=true`

#### Scenario: 同名覆盖

- **WHEN** 父账号与子账号都持有 `chat.basic` 且子账号行未过期
- **THEN** 子账号有效能力中该能力标记为非继承（自身行优先）

### Requirement: 能力整套分配 API

系统 SHALL 提供 `GET/PUT /api/admin/accounts/:id/capabilities`：GET 返回直接分配（含过期）
与有效能力；PUT 以整套替换语义幂等写入（未列出的直接能力被回收、列出的被授予/更新），
并逐项落 `capability.grant`/`capability.revoke` 审计。能力数据与事件 MUST NOT 包含价格字段。

#### Scenario: 整套替换幂等

- **WHEN** 管理员以 `[a, b]` PUT，随后再次以 `[a, b]` PUT
- **THEN** 两次结果一致（`a/b` 存在、其余直接能力被回收），重复请求不产生重复行

#### Scenario: 非管理员拒绝

- **WHEN** 非 admin 会话调用能力管理接口
- **THEN** 403，且不修改任何能力
