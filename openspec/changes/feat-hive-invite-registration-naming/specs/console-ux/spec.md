# console-ux Specification

## ADDED Requirements

### Requirement: 邀请注册导航与命令面板

控制台管理组 SHALL 以「邀请注册」作为邀请功能的唯一导航名，canonical 路径 SHALL 为
`/invite-registrations`；面包屑、命令面板条目与搜索关键词 MUST 同源使用该名称，
并 SHALL 可通过中文「邀请注册」与英文「Invite registration」检索。单张凭证在页面内
MAY 继续称「邀请码」。

#### Scenario: 导航与面包屑

- **WHEN** 管理员查看侧栏或进入 `/invite-registrations`
- **THEN** 侧栏条目、页面标题与面包屑均为「邀请注册」

#### Scenario: 中英文搜索

- **WHEN** 管理员在命令面板输入「邀请注册」或「Invite registration」
- **THEN** 均能命中并跳转到 `/invite-registrations`

### Requirement: 旧邀请路由不保留

`/invites` 与 `/admin/invites` MUST NOT 作为邀请注册页的 canonical 路径或兼容重定向；
访问旧路径 MUST 落入 404/NotFound。历史管理台路径收敛列表中的邀请条目 SHALL 删除。

#### Scenario: 旧路径不再收敛

- **WHEN** 请求 `/admin/invites` 或 `/invites`
- **THEN** 不被重定向到 `/invite-registrations`
