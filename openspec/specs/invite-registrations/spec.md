# invite-registrations Specification

## Purpose
TBD - created by archiving change feat-hive-invite-registration-naming. Update Purpose after archive.

## Requirements

### Requirement: 邀请注册命名与凭证边界

产品功能名 SHALL 统一为「邀请注册」（英文「Invite registration」）。导航、页面标题与描述、
按钮、空态、错误文案、命令面板关键词、能力组显示名、审计分类 MUST 使用该名称；
MUST NOT 再把「邀请码」用作功能名。单张凭证的输入框、复制按钮与列标题 MAY 继续称
「邀请码」/「Invite code」，但周边文案 MUST 体现「邀请注册」，且 MUST NOT 出现
「输入邀请注册」等把凭证当动作的病句。

#### Scenario: 功能名与凭证名共存

- **WHEN** 管理员打开邀请注册页面
- **THEN** 页面标题为「邀请注册」，创建按钮为「创建邀请注册」，凭证列/复制按钮仍为「邀请码」

#### Scenario: 凭证输入文案

- **WHEN** 访客在邀请注册模式下打开注册页
- **THEN** 输入框标签为「邀请码」，提交按钮为「完成邀请注册」，页面说明不是「输入邀请注册」

### Requirement: 管理面 API 与 CLI 命名

管理面邀请注册资源 SHALL 使用 canonical 路径 `/api/admin/invite-registrations`，
操作 ID SHALL 为 `security-admin-invite-registrations-list|create|revoke`，
创建/吊销响应字段 SHALL 为 `inviteRegistration`。CLI SHALL 提供
`hive invite-registrations list|create|revoke`。旧路径 `/api/admin/invites` 与旧命令
`hive invites …` MUST NOT 继续提供（Alpha 零兼容）。

#### Scenario: 列表接口

- **WHEN** 管理员请求 `GET /api/admin/invite-registrations?page=1&pageSize=20`
- **THEN** 返回邀请注册分页；`GET /api/admin/invites` 不再作为可用 canonical 接口

#### Scenario: CLI 命令

- **WHEN** 执行 `hive invite-registrations list`
- **THEN** CLI 请求 `/api/admin/invite-registrations`；执行 `hive invites list` 为未知命令

### Requirement: 控制台路由与类型命名

控制台 canonical 路由 SHALL 为 `/invite-registrations`，页面组件与文件 SHALL 使用
`InviteRegistration` 命名。前端 DTO/类型/查询键 SHALL 使用 `InviteRegistration` /
`InviteRegistrationsPage` / `["admin","invite-registrations",…]`。旧 `/invites` 与
`/admin/invites` MUST NOT 作为 canonical 或重定向别名保留。

#### Scenario: 直达 canonical 路由

- **WHEN** 管理员访问 `/invite-registrations`
- **THEN** 渲染邀请注册页面，面包屑与导航标题均为「邀请注册」

#### Scenario: 旧路由不兼容

- **WHEN** 访问 `/invites`
- **THEN** 不渲染邀请注册页面（落入 NotFound），不提供 308/SPA 重定向

### Requirement: 数据模型命名

数据库表 SHALL 为 `invite_registrations` 与 `invite_registration_redemptions`，
核销外键列 SHALL 为 `invite_registration_id`；索引与约束 SHALL 随表名同步。
迁移 MUST 提供可回滚的 Down 段。授权权限 slug（`invites:*`）、注册模式枚举 `invite`、
账户创建来源 `invite` 与审计事件 ID（`invite.*`/`register.invite`）SHALL 保持不变，
但所有用户面标签 MUST 显示「邀请注册」。

#### Scenario: 迁移后可读写

- **WHEN** 在既有库上应用本 change 的迁移
- **THEN** 邀请注册列表/创建/吊销/核销仍工作，旧表名 `invites` 不再存在

#### Scenario: 历史授权标识不变

- **WHEN** 检查既有 `capability_grants`、`api_tokens.scopes` 与审计事件
- **THEN** `invites:read|write|revoke`、`invite` 来源值与 `invite.*` 事件 ID 保持原值，
  仅展示标签变为「邀请注册」
