# Proposal: feat-hive-cli-parity（UI/CLI 平价 lint）

## Why

Hive 的契约设计是 API-first：每个 huma operation 在 `server/internal/httpapi/cli_operations.go`
声明 CLI audience/name，OpenAPI 带 `x-hive-*`，CLI 由 `hive gen` 生成。但当前约束不完整：

- 新增操作可以标成 `browser` 而没有任何解释；
- `browser` 的理由散落在 CLI 测试的 `excludedOperations`，不在服务端单一信源；
- 邮件 14 个操作就是 `browser`，CLI coverage gate 实际是红的；
- 没有“默认暴露”的强制规则，开发者可以静默把业务能力做成 UI-only。

本 change 增加一层 **CLI parity lint**：新增 API 默认必须暴露 CLI；确实只适合浏览器会话的
操作必须用 `// hive-cli:ignore <reason>` 说明，否则 CI 红。

## What Changes

- **单一信源**：`cliOperation` 增加 `Reason`；browser 条目必须带非空、非模板化理由；
  OpenAPI 写 `x-hive-reason`；CLI coverage 测试读取该字段，删除重复的 `excludedOperations`。
- **默认暴露**：任何 operation 缺少 audience 或 user/admin 缺少 name → lint 失败，错误提示
  “默认应暴露 CLI；若仅浏览器使用，请加 `// hive-cli:ignore <reason>`”。
- **lint-ignore**：browser 操作在 `cli_operations.go` 条目上方写
  `// hive-cli:ignore <至少 20 字的理由>`；lint 用 Go AST 校验注释存在且匹配 operationId。
- **门禁**：新增 `pnpm lint:cli`（或 `hive spec lint-cli`）执行：
  1. OpenAPI 每个 operation 有完整 x-hive 元数据；
  2. browser 有 ignore 理由；user/admin 有 name；
  3. `hive gen --check` 无漂移；
  4. 生成的命令表与 OpenAPI 一一对应；
  5. 输出 browser-only 例外清单，便于 review。
- **CI**：`.github/workflows/cli.yml` 增加 lint step；`server` 测试也覆盖 lint 纯函数。
- **存量修复**：把 mail/webmail 操作从 browser 改 user/admin，补 CLI 命令并重生成。
- **文档**：`cli/README.md` + `docs/cli-parity.md` 写清新增 API 的默认动作、ignore 语法、
  例外评审标准；OpenSpec change 模板加“CLI 同步”检查项。

## Impact

- `server/internal/httpapi/cli_operations.go`、spec emit/check、CLI coverage 测试、CI。
- 邮件/Webmail 操作 audience 变更，生成新 CLI 命令；不改变 HTTP 行为。
- 后续新增 API 的默认路径：先写 operation → 默认 user/admin → `hive gen`；browser-only 必须解释。
- 不改变 auth/login/register/consent 等浏览器安全面的排除策略。

## Non-goals

- 不自动把 UI 的按钮行为翻译成 CLI 命令（一个功能可能多 API，命令设计仍需人审）。
- 不把登录/注册/OIDC 同意页暴露给 CLI。
- 不替代 OpenSpec change 评审；lint 只保证 API 层没有静默 UI-only。
