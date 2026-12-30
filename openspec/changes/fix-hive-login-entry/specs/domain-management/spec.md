# domain-management Specification (delta: fix-hive-login-entry)

## MODIFIED Requirements

### Requirement: CLI 与控制台平价

Hive SHALL 将 12 个 `/api/domains*` 操作映射为 `hive domains channels list|get|create|update|delete|test`、`hive domains ram-accounts list`、`hive domains list`、`hive domains records list|create|update|delete`（create/update/delete 需 `--yes`）；控制台 SHALL 提供 `/domains` 页面（通道、域名、解析记录），覆盖五态并用 `can("domains:read")`/`can("domains:write")` 能力门，禁 accountType 枚举；「域名管理」条目只在管理端（hive）「应用」组按 `domains:read` 显示（admin 直通），用户端（accounts）不再显示该导航项（`/domains` 仍按 domains 权限门可达）；旧 `/admin/domains` 收敛到 `/domains`。

#### Scenario: CLI 覆盖

- WHEN 运行 `hive spec lint-cli` 与 CLI 覆盖测试
- THEN 12 个 `domains-*` 操作均映射到 `hive domains ...`，无缺失/漂移；通道/记录写操作需 `--yes`。

#### Scenario: 控制台五态与能力门

- GIVEN 非 admin 账号无 `domains:read`
- WHEN 直接访问 `/domains`
- THEN 显示权限不足态且不请求域名接口；有权限时覆盖加载/空/错误/成功态与通道、域名、记录操作。

#### Scenario: 导航条目

- GIVEN 账号持有 `domains:read`（或 admin）
- WHEN 渲染侧栏与命令面板
- THEN 管理端（hive）「应用」组显示「域名管理」条目（`/domains`，缺能力隐藏、admin 直通）；用户端（accounts）扁平导航不显示该条目，`/domains` 仍按 `domains:read` 能力门可达。
