# Tasks: feat-hive-env-unification

## 1. Env 迁移与契约

- [x] 1.1 从服务器 `/opt/fde2e/hive/.env` 合并键到 `fde2e-hive-v0/.env`（0600；保留
  `RESEND_API_KEY`；不回显值；不提交）
- [x] 1.2 补 `HIVE_ADMIN_USERNAME` / `HIVE_ADMIN_PASSWORD` / `HIVE_ADMIN_EMAIL` /
  `HIVE_ADMIN_DISPLAY_NAME` / `MAIL_SYSTEM_FROM`；生成强随机管理员密码
- [x] 1.3 `deploy/hive/env.example` 更新占位符与注释；`scripts/hive-env-check` 校验必需键、
  整数/URL/布尔格式，输出脱敏摘要
- [x] 1.4 `deploy-go.sh` 解析 `HIVE_ENV_FILE`（显式覆盖 → 工作区 `../../fde2e-hive-v0/.env`
  → 子仓 `.env`），部署前备份/投递 env（0600），失败可回滚
- [x] 1.5 部署后执行 `hive admin set-password`（幂等），用 env 凭据重置 `hiveowner`；
  写审计；密码不落日志
- [x] 1.6 `pnpm hive:login` + README「如何登录 Hive 后台」；打印 URL/用户名/密码键名，
  不回显密码

## 2. 验证

- [x] 2.1 `bash deploy/hive/deploy-go.sh` 从干净 worktree 成功；服务器 env 为 0600；
  `.env.pre-deploy` 备份存在（2026-12-02 实测 tag go-202612021230）
- [x] 2.2 用 `HIVE_ADMIN_USERNAME` + `HIVE_ADMIN_PASSWORD` 登录 `https://hive.fde2e.com/login` 200；
  控制台可见管理员导航（实测 role=admin，mailboxes 200）
- [x] 2.3 旧 env 回滚演练：把 `.env.pre-deploy` 恢复后 API 仍健康（healthz=200，随后恢复新 env，登录 200）
- [x] 2.4 `git status`/`git diff --cached` 无 `.env`/secret；`hive-env-check` 通过
- [x] 2.5 Go 测试、spec check、前端 typecheck、`openspec validate --strict` 全绿

## 3. 收尾

- [x] 3.1 子仓提交推送；主仓指针更新；change archive
  - 2026-12-05 复核：`86165e1` 已合入 main；生产 env 单一来源/回滚演练已记录；
    执行 archive。
