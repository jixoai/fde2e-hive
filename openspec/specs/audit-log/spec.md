# audit-log Specification

## Purpose
TBD - created by archiving change hive-console-redesign. Update Purpose after archive.

## Requirements

### Requirement: 审计读面（作用域自适应）

系统 SHALL 提供 `GET /api/audit`：普通登录用户返回**本人**发起的审计事件；admin 可请求
全站事件并按 actor 过滤。响应 SHALL 为只读事件流，按时间倒序，支持游标分页
（cursor/limit），MUST NOT 提供修改或删除能力。事件 SHALL 复用既有审计写入
（账户、域名、通道、能力、WebRTC 等子系统已落审计），本能力只提供**读取面**。

#### Scenario: 普通用户只见自己的事件

- **WHEN** 普通账号请求 `GET /api/audit`
- **THEN** 仅返回其本人作为操作者的事件，不泄漏他人事件

#### Scenario: admin 全站与按 actor 过滤

- **WHEN** admin 请求 `GET /api/audit?scope=all&actor=<id>`
- **THEN** 返回全站事件并可按 actor 过滤；非 admin 携带 `scope=all` 时被拒（403 或降级为本人）

#### Scenario: 游标分页稳定

- **WHEN** 客户端以返回的 `nextCursor` 连续请求
- **THEN** 结果为稳定的时间倒序分页，无重复、无跳漏

### Requirement: 审计事件字段与敏感信息边界

审计事件 SHALL 至少含：`id`、`actorId`、`actorUsername`、`action`、`targetType`、`targetId`、
`result`（成功/失败）、`reason`（可选）、`createdAt`（timestamptz）。响应 MUST NOT 包含
cookie、authorization、会话令牌、API 令牌明文或密码；任何凭据类字段 MUST 以哈希/前缀/省略
形式呈现或不返回。

#### Scenario: 敏感字段不外泄

- **WHEN** 检查任一审计响应体
- **THEN** 不含 cookie/authorization/令牌明文/密码字段；涉及凭据的动作仅出现前缀或动作名

#### Scenario: 失败事件可审

- **WHEN** 某管理动作被拒（如非 admin 调管理接口）
- **THEN** 审计中存在该动作的失败事件（`result=failed`），且带可读 `reason`

### Requirement: 审计日志页面

控制台 SHALL 提供 `/audit` 页面：只读表格（时间/操作者/动作/对象/结果）+ 工具条
（动作类型筛选、时间范围；admin 额外 actor 过滤）+ 游标「加载更多」；MUST 覆盖
加载/空/错误/权限不足四态，且 390/1280 与亮暗主题可用。

#### Scenario: 只读无行操作

- **WHEN** 渲染审计列表行
- **THEN** 行内无任何编辑/删除操作，仅展示字段

#### Scenario: 空态引导

- **WHEN** 无审计记录
- **THEN** 呈现空态「暂无审计记录」并说明「关键操作会记录在这里」
