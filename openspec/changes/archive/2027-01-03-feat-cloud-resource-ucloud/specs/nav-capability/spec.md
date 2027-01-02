# nav-capability Specification (delta: feat-cloud-resource-ucloud)

## ADDED Requirements

### Requirement: 云资源导航条目按 cloud:read 显示

hive 管理端侧栏与命令面板 SHALL 在「应用」组提供「云资源」条目（路由 `/cloud`，图标 lucide 单色），
能力门为 `cloud:read`（admin 直通；`cloud:operate` 蕴含 `cloud:read` 故可见）。非 admin 账号未授予任何
`cloud:*` 能力时 MUST 隐藏该条目；accounts 用户端扁平导航 MUST NOT 出现「云资源」控制台条目。
动作按钮（启动/停止/重启）SHALL 以 `can("cloud:operate")` 为能力门显隐，缺能力时 MUST NOT 渲染可触发动作
或调用动作端点。

#### Scenario: admin 直通可见

- GIVEN internal admin 账号
- WHEN 渲染 hive 管理端侧栏与命令面板
- THEN 「应用」组出现「云资源」条目，点击进入 `/cloud`；动作按钮可见

#### Scenario: 无能力隐藏且 API 同源

- GIVEN 非 admin internal 账号未被授予 `cloud:read`
- WHEN 渲染 hive 管理端侧栏或直接访问 `/cloud`
- THEN 侧栏不出现「云资源」条目，直接访问显示缺少 `cloud:read` 的权限不足态；调用 `/api/cloud/instances` 返回 403

#### Scenario: 用户端不出现

- GIVEN 任意账号打开 `account.fde2e.com` 用户端
- WHEN 渲染用户端扁平导航
- THEN 不出现「云资源」等控制台条目
