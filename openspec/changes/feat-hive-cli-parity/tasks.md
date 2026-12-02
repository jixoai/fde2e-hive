# Tasks: feat-hive-cli-parity

## 1. 单一信源

- [ ] 1.1 `cliOperation` 增加 `Reason`；browser 条目必须非空；OpenAPI 写 `x-hive-reason`
- [ ] 1.2 删除 CLI `excludedOperations` 重复表，coverage 测试只读 `x-hive-reason`
- [ ] 1.3 `hive spec emit/check` 把 reason 纳入漂移门

## 2. lint

- [ ] 2.1 新增 `server/internal/httpapi/cli_parity_lint_test.go`（Go AST + OpenAPI）：
  - 每个 operation 必须有 audience；
  - user/admin 必须有 `hive ` 命令名；
  - browser 必须有 `// hive-cli:ignore: <>=20 字理由>`，且 operationId/理由匹配；
  - browser 例外清单输出；
  - 生成表与 OpenAPI 一一对应
- [ ] 2.2 新增 `pnpm lint:cli` / `hive spec lint-cli`，失败信息给出默认建议：
  “默认应暴露 CLI；如仅浏览器使用，加 `// hive-cli:ignore: 理由`”
- [ ] 2.3 CI `.github/workflows/cli.yml` 增加 lint step；本地 `pnpm lint` 可跑

## 3. 存量修复

- [ ] 3.1 mail 操作从 browser 改 user/admin（自助 user，管理 admin），补 `x-hive-name`
- [ ] 3.2 Webmail BFF 操作改 user，补 `hive mail inbox/read/send` 等命令
- [ ] 3.3 `hive gen` 重生成；`go test ./...`（CLI/Server）全绿
- [ ] 3.4 仅保留 auth/login/register/password/oauth consent 等 browser 例外，并逐条理由

## 4. 文档与验证

- [ ] 4.1 `cli/README.md` + `docs/cli-parity.md`：新增 API 默认动作、ignore 语法、评审标准
- [ ] 4.2 OpenSpec change 模板加“CLI 同步”检查项
- [ ] 4.3 负例测试：缺 audience、browser 无理由、理由过短、user 缺 name、生成漂移
- [ ] 4.4 真实命令 smoke：`hive mail me`、`hive mailboxes list`、`hive mail send --help`
- [ ] 4.5 子仓提交推送；主仓指针；archive
