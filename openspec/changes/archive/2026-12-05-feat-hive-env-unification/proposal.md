# Proposal: feat-hive-env-unification（Hive env 单一来源 + 管理员登录恢复）

## Why

Hive 生产 env 目前只存在于服务器 `/opt/fde2e/hive/.env`，本地 `fde2e-hive-v0/.env`
仅有 `RESEND_API_KEY`。结果是：

- 本地无法复现部署，`deploy-go.sh` 依赖服务器手工维护的 env；
- Owner 不知道 Hive 后台管理员账号/密码，登录入口事实不可发现；
- 邮件、隧道、数据库、WebRTC 等密钥散落在服务器与团队 env，排障靠 ssh 翻文件；
- 每次部署都可能覆盖/丢失服务器手工变更。

本 change 把 Hive 运行时 env 收敛到 **`fde2e-hive-v0/.env`**（gitignored、0600），
并把“管理员登录可用”做成部署后的可验证事实。

## What Changes

- **单一 env 源**：`fde2e-hive-v0/.env` 保存 Hive 全部运行时键；首次从服务器
  `/opt/fde2e/hive/.env` 合并迁移，保留现有 `RESEND_API_KEY`；服务器文件由部署生成，
  不再手工编辑。
- **env 契约**：新增 `HIVE_ADMIN_USERNAME` / `HIVE_ADMIN_PASSWORD` /
  `HIVE_ADMIN_EMAIL` / `HIVE_ADMIN_DISPLAY_NAME` / `MAIL_SYSTEM_FROM`；
  `deploy/hive/env.example` 只留占位符；`scripts/hive-env-check` 校验必需键与格式，
  输出 **脱敏** 摘要。
- **deploy-go.sh**：支持 `HIVE_ENV_FILE`（默认解析 `fde2e-hive-v0/.env`）；
  部署前备份服务器旧 env 为 `.env.pre-deploy.<stamp>`（0600），投递新 env（0600），
  再 `docker compose --env-file` 启动；失败可回滚。
- **管理员登录恢复**：新增 `hive admin set-password`（或 `bootstrap-admin --reset-password`），
  按 `ADMIN_USERNAME` / `ADMIN_PASSWORD` 创建/提升/重置管理员；写审计；部署时幂等执行。
- **可发现性**：`pnpm hive:login` 输出登录 URL、用户名、密码所在键名（不回显值）；
  `deploy/hive/README.md` 增加「如何登录 Hive 后台」；`.env` 顶部注释列出入口与键说明。
- **安全**：`fde2e-hive-v0/.env` 0600、gitignored；部署日志/命令不回显 secret；
  `git diff --cached` 敏感扫描进提交前检查。

## Impact

- 新增/修改：`fde2e-hive-v0/.env`（不入库）、`deploy/hive/deploy-go.sh`、
  `deploy/hive/env.example`、`deploy/hive/README.md`、`server/cmd/hive/main.go`、
  `server/internal/bootstrap/`、`server/internal/httpapi/`（仅 CLI 文档，无新 HTTP）。
- 运维：首次迁移需读取服务器 env 一次（root），之后本地为唯一源；服务器保留回滚备份。
- 不改变：应用 API、数据库 schema、邮件/隧道/WebRTC 运行逻辑。

## Non-goals

- 不把 env 提交到 git；不把 secret 写入前端/日志/报告。
- 不替换现有 `docker-compose.go.yml` 的 env 读取方式（仍用 `--env-file`）。
- 不在本 change 实现邮箱登录；管理员登录先用 username。
