# hive-env Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 管理员登录可恢复

部署 SHALL 提供幂等的管理员凭据同步：按 `HIVE_ADMIN_USERNAME` / `HIVE_ADMIN_PASSWORD`
创建、提升或重置管理员账号（MUST 满足 `realm='internal'`、`actor_kind='human'`、`role='admin'`），
写审计，且不在日志/命令回显密码。系统 SHALL 提供 `pnpm hive:login` 输出登录 URL、用户名和密码
所在键名，帮助 Owner 找到入口；由于统一登录中心迁移到 accounts.fde2e.com，登录 URL MUST 指向
accounts 域（含 hive 管理端 `redirectTo` 或管理端入口），不再输出 hive 域 `/login` 密码直登页。

#### Scenario: 首次/重复部署后登录

- **WHEN** deploy 完成并以 env 中的管理员凭据访问统一登录中心 accounts.fde2e.com（经 `pnpm hive:login` 输出的 URL）
- **THEN** 登录成功并经 hive 回跳/SSO 换取进入管理控制台；重复部署不会创建重复账号，只会重置同一账号密码

#### Scenario: 管理员同步满足 realm 约束

- **WHEN** 管理员账号已存在但 `realm != 'internal'` 或 `actor_kind != 'human'`
- **THEN** 部署脚本 MUST 拒绝提升为 admin（或按迁移修复后重试），不产生越权 admin 账号，写失败审计

#### Scenario: 回滚

- **WHEN** 新 env 导致启动失败
- **THEN** 运维可用服务器 `.env.pre-deploy.<stamp>` 恢复上一份 env 并重启，API 恢复健康
