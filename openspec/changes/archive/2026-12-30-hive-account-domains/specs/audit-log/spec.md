# audit-log Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 审计事件字段与敏感信息边界

审计事件 SHALL 至少含：`id`、`actorId`、`actorUsername`、`action`、`targetType`、`targetId`、
`result`（成功/失败）、`reason`（可选）、`createdAt`（timestamptz）。响应 MUST NOT 包含
cookie、authorization、会话令牌、API 令牌明文或密码；任何凭据类字段 MUST 以哈希/前缀/省略
形式呈现或不返回。新增的员工/客户/组织/模板/应用发布状态管理动作 MUST 落审计（meta 含操作者
与目标 realm、`actor_kind`、模板 id、应用 key/发布状态、org/成员/角色/席位/邀请 id、客户归属
企业等元数据）；失败管理动作（403/400）MUST 记录 `result=failed` 与可读原因。

#### Scenario: 敏感字段不外泄

- **WHEN** 检查任一审计响应体
- **THEN** 不含 cookie/authorization/令牌明文/密码字段；涉及凭据的动作仅出现前缀或动作名

#### Scenario: 失败事件可审

- **WHEN** 某管理动作被拒（如非 admin 调管理接口或外部账号越界调用）
- **THEN** 审计中存在该动作的失败事件（`result=failed`），且带可读 `reason`

#### Scenario: 新域管理动作可追溯

- **WHEN** 管理员创建/禁用员工、套用权限模板、切换应用发布状态或禁用客户
- **THEN** 审计事件包含操作者、目标主体/模板/应用、结果与必要元数据（不含凭据）

#### Scenario: 组织成员与席位邀请可审

- **WHEN** 管理员创建/停用组织、添加/移除成员、变更角色、调整席位上限或创建/吊销组织邀请
- **THEN** 审计事件包含操作者、组织与成员/角色/席位/邀请目标、动作与 `result`
- **AND** 失败动作 `result=failed` 且带可读 `reason`；不记录任何凭据
