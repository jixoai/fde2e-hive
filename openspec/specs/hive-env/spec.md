# hive-env Specification

## Purpose
定义 Hive 部署的单一 env 源（fde2e-hive-v0/.env → 服务器 /opt/fde2e/hive/.env）、管理员凭据同步与身份入口，以及生产镜像构建的静态链接门禁（distroless/static 可执行）。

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

### Requirement: 部署镜像静态链接门禁

`deploy/hive/deploy-go.sh` 与 `deploy/hive/Dockerfile.go` 构建 linux/amd64 `hive` / `hive-worker`
MUST 携带 `-tags nodynamic`（gen2brain/webp 无动态库的纯 Go 实现），保证二进制为 statically
linked，可在 distroless/static 镜像中执行；镜像 COPY MUST 保留可执行位（`--chmod=0755`）。
`deploy-go.sh` MUST 在投递前用 `file` 做 fail-closed 校验：两二进制任一不满足 `statically linked`
（含 `file` 缺失/二进制缺失）MUST 失败退出（不投递坏镜像）。

#### Scenario: 静态链接构建通过

- **WHEN** 以 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags nodynamic ./cmd/hive` 构建
- **THEN** 产出 `statically linked` 二进制；`deploy-go.sh` 构建门禁放行并正常部署

#### Scenario: 动态链接二进制被门禁拦截

- **WHEN** 构建缺 `-tags nodynamic`（`file` 报 `dynamically linked`）或 `file` 命令/二进制缺失
- **THEN** `deploy-go.sh` 在 build 阶段失败退出（fail-closed），不投递镜像、不切容器；失败原因提示缺 `-tags nodynamic` 或非静态链接

#### Scenario: 镜像内二进制可执行位

- **WHEN** 构建计入镜像的 `hive` / `hive-worker`（本地 umask 可能为 077）
- **THEN** 镜像内 `/usr/local/bin/hive` 与 `/usr/local/bin/hive-worker` 为 0755，distroless nonroot 用户可执行
