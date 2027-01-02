# test-fixtures Specification

## Purpose
测试夹具引擎（Shift-Left）：声明式场景事务化生成多账号与多步骤测试数据，完成后两阶段自动清理（含邮件引擎账号），配合 TTL janitor 与管理 API，避免一次性 E2E 脚本在库中留下孤儿账号、邮箱与审计噪声。

## Requirements

### Requirement: 测试夹具配置开关 fail-closed

服务 SHALL 读取 `TEST_FIXTURES_ENABLED`（默认 false）、`TEST_FIXTURES_ALLOW_PRODUCTION`（默认 false）、`TEST_FIXTURES_TTL_MINUTES`（默认 60，范围 5–1440）、`TEST_FIXTURES_JANITOR_INTERVAL_SECONDS`（默认 60，范围 5–86400）。当 `TEST_FIXTURES_ENABLED=true` 且 `HIVE_ENV=production` 且 `TEST_FIXTURES_ALLOW_PRODUCTION!=true` 时，配置校验 MUST 返回错误使启动失败。夹具关闭时，所有夹具端点 MUST 对任何调用方（匿名、非管理员、管理员）返回 404 `E_NOT_FOUND`。

#### Scenario: 生产启用但未显式允许

- **WHEN** `HIVE_ENV=production`、`TEST_FIXTURES_ENABLED=true`、`TEST_FIXTURES_ALLOW_PRODUCTION` 未设置
- **THEN** `Config.ValidateForServe` 返回包含 `TEST_FIXTURES_ALLOW_PRODUCTION` 的错误，进程拒绝启动

#### Scenario: 生产双开关放行

- **WHEN** `HIVE_ENV=production`、`TEST_FIXTURES_ENABLED=true`、`TEST_FIXTURES_ALLOW_PRODUCTION=true`
- **THEN** 配置校验通过

#### Scenario: TTL 与 janitor 间隔范围

- **WHEN** `TEST_FIXTURES_TTL_MINUTES=3` 或 `TEST_FIXTURES_JANITOR_INTERVAL_SECONDS=1`
- **THEN** 配置加载返回范围错误

#### Scenario: 夹具关闭时端点不可用

- **WHEN** 管理员、非管理员或匿名调用 `POST /api/admin/test-fixtures/runs` 且 `TEST_FIXTURES_ENABLED=false`
- **THEN** 均返回 404 `E_NOT_FOUND`，不创建任何账号或 run

### Requirement: 夹具声明式场景与事务化生成

引擎 SHALL 解析 JSON 场景（`name`、`ttlMinutes`、`autoCleanup`、`accounts[]`、`steps[]`），严格拒绝未知字段；MUST 限制账号数 ≤50、步骤数 ≤200、请求体 ≤256KiB；`ttlMinutes` 范围 MUST 与配置一致（5–1440）。`Apply` MUST 在单个数据库事务内先按声明顺序创建账号，再按顺序执行步骤；任一步失败 MUST 回滚整轮，不残留账号、授权、邮箱、令牌或 run 行。

#### Scenario: 失败步骤整轮回滚

- **WHEN** 场景包含一个先 `create_account` 后引用不存在能力的 `grant_capability`
- **THEN** `Apply` 返回可读错误，数据库中该轮账号、授权与 `test_fixture_runs` 行均为 0 条

#### Scenario: 未知字段被拒

- **WHEN** 场景 JSON 含未知顶层或步骤字段（如 `accuonts`）
- **THEN** 解析失败并返回校验错误（HTTP 400 `E_VALIDATION`）

#### Scenario: 多账号多步骤组合

- **WHEN** 场景创建内部人类账号 A、B 与 AI 员工 C，授予能力、写属性、签 API 令牌、建邮箱、挂靠 C 给 A 并签挂靠令牌
- **THEN** 全部成功；handles 返回全部账号（含一次性密码）与令牌明文，数据库行与既有管理 API 语义一致

#### Scenario: create_account 支持 status

- **WHEN** 步骤 `create_account` 指定 `status: "banned"`
- **THEN** 该账号以 `banned` 状态创建并如实反映在 handles 中

### Requirement: 密钥仅一次性回显

生成的密码与 API 令牌明文/挂靠令牌明文 MUST 只在 `Apply` 返回值（HTTP 响应 handles）中出现一次；`test_fixture_runs.spec/meta`、`test_fixture_accounts`、`audit_events`、日志 MUST NOT 包含任何密码或令牌明文/哈希，只允许非敏感元数据（key、username、前缀、id）。

#### Scenario: 库中无明文

- **WHEN** 生成并检查 `test_fixture_runs`、审计行与表数据
- **THEN** 任何字段都不包含响应 handles 中的密码或令牌明文

### Requirement: 定向邮件处理（不触碰其他账号）

夹具的 `reconcile_mail` 与清理 MUST 只通过按 mailbox id 定向处理的 `mail.Service.ProcessMailboxJobs` 驱动本 run 邮箱的作业，MUST NOT 调用全量 `ReconcileOnce`（其 `scanNewAccounts`/`scanAccountStatus`/`reconcileDomains`/`syncUsage` 会给无关真实账号或本 run 未声明邮箱的账号自动建邮箱）。定向接口 MUST 支持重驱动被退避推迟或失败的 delete 作业，以便有界清理循环收敛。

#### Scenario: 无邮箱 run 账号不被自动开通

- **WHEN** 场景含账号 A（有 create_mailbox）与账号 B（无邮箱步骤），执行 `reconcile_mail` 再清理
- **THEN** B 不产生任何 mailbox 行；清理后无孤儿引擎账号、无 active `mail_addresses`，引擎创建/删除计数平衡

#### Scenario: 无关真实账号不受影响

- **WHEN** 库中存在无邮箱的真实 active internal human 账号，执行 Apply（含 create_mailbox + reconcile_mail）与 Cleanup
- **THEN** 该真实账号 mailbox 数仍为 0、无引擎账号、无新增 mail 审计

### Requirement: 两阶段自动清理（邮件引擎安全）

`Cleanup` SHALL 幂等且并发安全：以每 run advisory lock 串行化（等待有界），状态机将 run 置为 `cleaning`。对每个本 run 账号的所有邮箱 MUST 软删并入队 delete；邮件服务启用时 MUST 用定向接口在有界循环内驱动 delete 作业到 `done`。尚未确认引擎销毁前 MUST NOT 删除账号，返回 409 可重试并置 `failed`+`retryable`。删除账号前 MUST 复检该账号下所有邮箱：仍有 live 邮箱或未确认引擎销毁则重新入队并返回可重试。确认后删账号、删本 run 全部账号/邮箱（含 deleted 历史）/令牌/挂靠相关审计行、写一条 `test_fixture.run.cleanup`，置 `cleaned`。

#### Scenario: 引擎删除未确认不删账号

- **WHEN** 邮箱已有 `provider_account_id` 且 delete 作业未完成或引擎失败
- **THEN** 清理返回 409 可重试错误，账号与邮箱行仍存在，run 为 `failed` 且 meta.retryable=true

#### Scenario: 作业完成后重试成功

- **WHEN** delete 作业被处理为 `done` 后再次清理
- **THEN** 返回成功，账号与令牌级联删除，审计只留一条汇总事实，run 状态为 `cleaned`

#### Scenario: 删除前复检拦截快照后新邮箱

- **WHEN** 初始快照之后账号下出现新的 live 邮箱（如后台自动开通）
- **THEN** 清理不删除账号，重新入队 delete 作业并返回可重试；重试后该邮箱经引擎确认删除

#### Scenario: 删除历史邮箱仍清审计

- **WHEN** 首次清理已软删邮箱并入队 delete，第二次清理时该邮箱为 deleted 历史
- **THEN** 以 `target_id=mailboxID` 记录的 `mail.mailbox.create` 等审计行仍被删除

#### Scenario: 二次清理幂等

- **WHEN** 对已 `cleaned` 的 run 再次调用删除
- **THEN** 返回 200 成功，`accountsDeleted=0`，不新增汇总审计

#### Scenario: 并发清理不重复审计

- **WHEN** 两个请求同时清理同一 run
- **THEN** 只有一方执行清理，另一方等待或得到已完成结果，错误为 0 且汇总审计仅一条

#### Scenario: 无邮件服务时直接清理

- **WHEN** 邮件服务未配置且邮箱无引擎账号
- **THEN** 邮箱行与地址被清理且不阻塞，账号级联删除成功

### Requirement: TTL janitor 自动清理与失败分类

后台 janitor SHALL 每 `TEST_FIXTURES_JANITOR_INTERVAL_SECONDS` 调用 `CleanupExpired`：以 `FOR UPDATE SKIP LOCKED` 原子领取过期 `auto_cleanup=true` 的 run，含 `active`、`failed`+meta.retryable、以及 stale `cleaning`；终态失败（meta.terminal=true，如 FK RESTRICT）MUST NOT 自动重试。MUST NOT 影响真实账号；`StartJanitor` 在 ctx 取消时退出。每个 run 至多写一条 `test_fixture.run.cleanup.fail` 审计（重复 tick 不重复写）。

#### Scenario: 可重试失败在引擎恢复后被 janitor 清掉

- **WHEN** 过期 run 首轮因引擎 delete 失败 → `failed`+retryable；引擎恢复后再次 `CleanupExpired`
- **THEN** 账号被删除、run `cleaned`、汇总审计 1 条；重复失败 tick 不新增 cleanup.fail

#### Scenario: 终态失败不自动重试

- **WHEN** 清理因 FK RESTRICT 失败留下 `failed`+terminal
- **THEN** 后续 `CleanupExpired` 跳过它且不再写 cleanup.fail；显式 DELETE 在解除引用后仍可清理

#### Scenario: 不清理未过期或非自动清理 run

- **WHEN** run 未过期或 `auto_cleanup=false`
- **THEN** `CleanupExpired` 跳过它

### Requirement: 管理 HTTP API 与权限门

夹具端点 MUST 位于 `/api/admin/test-fixtures/*` 并沿用 `/api/admin/*` 的 hive 受众 + internal human admin 门与 `requireAdminConsole`。`POST /runs` 201 返回 run 与 handles（`Cache-Control: no-store`）；`GET /runs` 返回最近 50 条；`GET /runs/{id}` 永不含明文；`DELETE /runs/{id}` 返回清理计数，引擎未排空返回 409 可重试；`POST /cleanup-expired` 返回计数。写审计 `test_fixture.run.create` 与 `test_fixture.run.cleanup`/`.cleanup.fail`；审计读侧 allowlist MUST 保留 `accounts`/`state`/`error` 等夹具事实键。

#### Scenario: 启用时匿名与越权被拒

- **WHEN** 启用状态下匿名、外部账号、令牌会话或非管理员访问夹具端点
- **THEN** 匿名 401，其余 403，不产生任何夹具数据

#### Scenario: 创建与清理审计可读

- **WHEN** 管理员创建 run 后清理并读 `/api/audit?all=1`
- **THEN** `test_fixture.run.create` 可见 `accounts` 计数，`test_fixture.run.cleanup` 可见 `state`，`test_fixture.run.cleanup.fail` 可见 `error`

### Requirement: QA JS 客户端（Shift-Left）

`qa/lib/test-fixtures.mjs` SHALL 提供 `createRun`、`cleanupRun`、`withFixtures`、`listRuns`、`cleanupExpired`（无新 npm 依赖，内置 fetch）。助手 SHALL 支持双 origin：`baseUrl` 为 hive 域，`accountsUrl` 为 accounts 域（默认由 baseUrl 推导 hive→account，本地单源同 baseUrl）。登录与 SSO consent 走 accounts 域；exchange 与 `/api/admin/*` 走 hive 域；Cookie 按 host 分桶（host-only，互不跨域）。`withFixtures` MUST 在 `finally` 中清理并在清理失败时重抛；助手 MUST NOT 打印密码/令牌，错误脱敏。

#### Scenario: withFixtures 异常时仍清理

- **WHEN** 回调抛出错误
- **THEN** 助手仍调用清理接口，然后重新抛出原错误；清理失败时抛出清理错误

#### Scenario: 生产两域拓扑可登录并调用管理 API

- **WHEN** hive 域 `/api/auth/login` 返回 404、accounts 域 `/api/admin/*` 返回 404
- **THEN** 助手在 accounts 域登录并 consent、在 hive 域 exchange 与会话调用 `/api/admin/test-fixtures/*`；accounts 与 hive 的 Cookie 互不发送到对方域

#### Scenario: 错误信息脱敏

- **WHEN** 创建 run 的响应包含一次性密码或令牌
- **THEN** 助手日志/错误文本不包含这些值，除非显式 `--reveal-secrets`

### Requirement: QA 夹具 CLI

`qa/test-fixtures/cli.mjs` SHALL 支持 `--scenario`、`--cleanup`、`--list`、`--cleanup-expired`、`--base-url`、`--accounts-url`、`--env-file`、`--reveal-secrets`。`--scenario` 模式 MUST 创建后自动清理；不带 `--reveal-secrets` 时 handles 中的密码与令牌 MUST 脱敏；`--env-file` 只在显式给出时读取；凭据 MUST NOT 被打印。

#### Scenario: CLI 默认脱敏并自动清理

- **WHEN** 运行 `cli.mjs --scenario <file>` 未加 `--reveal-secrets`
- **THEN** 输出 handles 的密码/令牌为掩码，且 run 在回调后自动清理

### Requirement: 夹具挂靠令牌确定性派生

`issue_attachment_token` MUST 使用共享派生包 `internal/attachmenttoken` 的 `Plaintext(key, tokenID)` 生成挂靠令牌明文与 prefix（`hive_` + base64url(HMAC-SHA256(key, "attachment-token\x00" + tokenID))，48 字符），与生产快捷登录派生同一实现，MUST NOT 使用随机明文。明文仍只经 `handles` 一次性返回；`api_tokens` 只存 `sha256` 哈希、非敏感 prefix 与 tokenId，审计只含 prefix/tokenId，绝不落明文。

#### Scenario: 夹具令牌与生产派生一致且不被快捷登录轮换

- **WHEN** 通过夹具创建 AI 员工、挂靠并执行 `issue_attachment_token`，随后受托方会话调用 `GET /api/agent-quick-access`
- **THEN** `handles` 返回的挂靠令牌明文等于 `attachmenttoken.Plaintext(key, tokenID)`；`GET /api/agent-quick-access` 返回同一明文且不产生 legacy rotate 审计；再以该明文作为 `X-Hive-Token` 调用 `/api/auth/me` 返回 200

#### Scenario: 夹具令牌明文仅一次性回显

- **WHEN** 检查夹具运行后的 `test_fixture_runs.spec/meta` 与 `audit_events`
- **THEN** 挂靠令牌明文不出现；审计仅含 `tokenId` 与非敏感 `tokenPrefix`，令牌行只存 `token_hash`

### Requirement: 挂靠令牌派生密钥由启用方注入

启用夹具的管理面 `POST /api/admin/test-fixtures/runs` MUST 把由 API `AUTH_SECRET` 经 `endpointcrypto.DeriveAgentQuickTokenKey` 派生的快捷令牌密钥注入 `testfixture.Options.AttachmentTokenKey`；直接调用引擎的启用方 MUST 显式注入同一密钥。`issue_attachment_token` 遇缺失 key MUST 返回明确的 typed 配置错误（503 `E_UNAVAILABLE`）并在写任何 run/账号/挂靠/令牌前失败，MUST NOT 静默回退随机明文。

#### Scenario: 缺少派生密钥返回配置错误

- **WHEN** 场景包含 `issue_attachment_token` 且调用方未注入 `testfixture.Options.AttachmentTokenKey`
- **THEN** `Apply` 在创建任何 run/账号/挂靠/令牌前返回 503 `E_UNAVAILABLE` typed 配置错误，数据库不残留任何行，也不生成随机明文

#### Scenario: 管理面注入生产同源密钥

- **WHEN** 管理员在 `AUTH_SECRET` 已配置时调用 `POST /api/admin/test-fixtures/runs` 执行 `issue_attachment_token`
- **THEN** 夹具令牌明文由 `AUTH_SECRET` 派生的密钥确定性推导，与 `GET /api/agent-quick-access` 使用的密钥一致
