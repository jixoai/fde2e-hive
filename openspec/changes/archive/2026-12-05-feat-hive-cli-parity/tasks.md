# Tasks: feat-hive-cli-parity

## 1. 单一信源

- [x] 1.1 `cliOperation` 增加 `Reason`；browser 条目必须非空；OpenAPI 写 `x-hive-reason`
- [x] 1.2 删除 CLI `excludedOperations` 重复表，coverage 测试只读 `x-hive-reason`
- [x] 1.3 `hive spec emit/check` 把 reason 纳入漂移门

## 2. lint

- [x] 2.1 新增 `server/internal/httpapi/cli_operations_test.go` + `server/internal/spec/lint.go`：
  - 每个 operation 必须有 audience；
  - user/admin 必须有 `hive ` 命令名；
  - browser 必须有 `Reason`（≥20 字，拒绝模板词），OpenAPI 输出 `x-hive-reason`；
  - `hive spec lint-cli` 输出 browser 例外清单；
  - 生成表与 OpenAPI 一一对应（CLI coverage 测试）
  - 注：理由采用 `Reason` 字段 + `x-hive-reason` 单一信源；Go AST 注释形式因重复文本易漂移未采用。
- [x] 2.2 新增 `pnpm lint:cli` / `hive spec lint-cli`，失败信息给出默认建议：
  “默认应暴露 CLI；如仅浏览器使用，加理由”
- [x] 2.3 CI `.github/workflows/cli.yml` 增加 lint step；本地 `pnpm lint:cli` 可跑

## 3. 存量修复

- [x] 3.1 mail 操作从 browser 改 user/admin（自助 user，管理 admin），补 `x-hive-name`
  - 已交付 `ee7239a`：控制面 mail 操作改 user/admin（`hive mail me`、`hive mail admin …`）；
    仅保留 `mail-me-password-reset` browser-only（需校验当前 Hive 密码，token 不得代持）。
- [x] 3.2 Webmail BFF 操作改 user，补 `hive mail inbox/read/send` 等命令
  - 已交付 `ee7239a`：Webmail 按操作要求 `mail:read`/`mail:write`/`mail:send`，未知路由 fail-closed；
    PAT 账号由凭据解析、`accountId` 一律 400；SSE 仍 browser-only。CLI 补齐 inbox/list/read/send/
    mailboxes/draft/attach 等命令。
- [x] 3.3 `hive gen` 重生成；`go test ./...`（CLI/Server）全绿
- [x] 3.4 仅保留 auth/login/register/password/oauth consent 等 browser 例外，并逐条理由
  - 当前 mail/webmail 也按 browser 记录 Reason；auth 安全面理由已逐条写入。

## 4. 文档与验证

- [x] 4.1 `cli/README.md` + `docs/cli-parity.md`：新增 API 默认动作、ignore 语法、评审标准
- [x] 4.2 OpenSpec change 模板加“CLI 同步”检查项
  - 主仓 `59c1e1285`：`tasks-template.md` 0.3 增加 audience/命令名 + lint-cli + gen --check 检查。
- [x] 4.3 负例测试：browser 无理由、理由过短、模板理由；缺 audience/name 由 `applyCLIOperations` 与生成漂移门覆盖
- [x] 4.4 真实命令 smoke：`hive mail me`、`hive mailboxes list`、`hive mail send --help`
  - 生产 `go-202612052245`：临时 PAT 登录后 `mail me/inbox/mailboxes list/list/read` 全 200；
    `send` 自投递成功（显式 requestId 与缺省自动生成各 1 封）；只读 PAT list 200 / send 403。
  - smoke 发现缺省幂等键 400，已由 `a4d3882` 修复（CLI 自动生成 requestId）并复测通过。
- [x] 4.5 子仓提交推送；主仓指针；archive
  - 子仓 `ee7239a` + `a4d3882` 已推送；change 已归档为
    `2026-12-05-feat-hive-cli-parity`，主规格 `openspec/specs/cli-parity/spec.md` 已生成；
    主仓指针随本次 docs 提交同步到最终子仓 HEAD。
