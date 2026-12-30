# hive-env Specification (delta: fix-hive-login-entry)

## MODIFIED Requirements

### Requirement: 管理员登录可恢复

部署 SHALL 提供幂等的管理员凭据同步：按 `HIVE_ADMIN_USERNAME` / `HIVE_ADMIN_PASSWORD` 创建、提升或重置管理员账号（MUST 满足 `realm='internal'`、`actor_kind='human'`、`role='admin'`），写审计，且不在日志/命令回显密码。系统 SHALL 提供 `pnpm hive:login` 输出登录 URL、用户名和密码所在键名，帮助 Owner 找到入口；登录 URL MAY 指向 hive 登录页 `https://hive.fde2e.com/login`（页内「使用 FDE2E 账户登录」）或 accounts 登录页带 `redirectTo`（脚本当前输出后者）；hive 域 `/login` MUST 不是密码直登页，仅入口页。

#### Scenario: 首次/重复部署后登录

- **WHEN** deploy 完成并以 env 中的管理员凭据访问 `pnpm hive:login` 输出的登录 URL（hive 登录页或 accounts 登录页带 `redirectTo`）
- **THEN** 经「使用 FDE2E 账户登录」/统一登录中心完成登录，并经 hive 回跳/SSO 换取进入管理控制台；重复部署不会创建重复账号，只会重置同一账号密码

#### Scenario: 管理员同步满足 realm 约束

- **WHEN** 管理员账号已存在但 `realm != 'internal'` 或 `actor_kind != 'human'`
- **THEN** 部署脚本 MUST 拒绝提升为 admin（或按迁移修复后重试），不产生越权 admin 账号，写失败审计

#### Scenario: 回滚

- **WHEN** 新 env 导致启动失败
- **THEN** 运维可用服务器 `.env.pre-deploy.<stamp>` 恢复上一份 env 并重启，API 恢复健康
