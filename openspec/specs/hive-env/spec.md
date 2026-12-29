# hive-env Specification

## Purpose
TBD - created by archiving change feat-hive-env-unification. Update Purpose after archive.

## Requirements

### Requirement: 单一运行时 env 源

Hive 运行时配置 SHALL 以 `fde2e-hive-v0/.env` 为唯一手写来源；该文件 MUST 被 gitignore、
权限 0600，且 MUST NOT 被提交或复制到其它子仓。服务器 `/opt/fde2e/hive/.env` SHALL 由
部署脚本从该文件生成，不得作为独立事实源手工维护。

#### Scenario: 本地部署读取单一 env

- **WHEN** 开发者从任一 Hive worktree 运行 `deploy/hive/deploy-go.sh`
- **THEN** 脚本解析到 `fde2e-hive-v0/.env`，校验必需键，将脱敏摘要写入日志，
  并把同一份 env 以 0600 投递到服务器

#### Scenario: 敏感值不入库

- **WHEN** 执行 `git add -A` 或提交前扫描
- **THEN** `.env` 与 secret 值不进入 staged diff；`hive-env-check` 只输出键名/掩码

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
