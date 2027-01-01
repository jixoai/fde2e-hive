# Proposal: feat-test-fixture-harness —— 测试夹具事务化生成与自动清理（Shift-Left）

## Why

Owner 在清理生产 Hive 库中约 153 个一次性 E2E 脚本留下的测试账号后提出（原文）：

> 「这方面需要想办法 Shift-Left，比如搞测试的时候，可以封装相关的测试集，方便通过相关的属性配置做相关的账号和账号数据生成（用一种事务的思路来设计接口，并且要支持多账号、多步骤组合的操作），完成后可以自动清理。」

现状问题：

- 一次性 E2E 脚本（`/private/tmp/*.mjs`）直接散调管理 API（`POST /api/admin/accounts`、`POST /api/admin/mailboxes`、`POST /api/admin/agent-attachments` 等）创建账号、邮箱、令牌、挂靠关系；没有统一的清理路径。
- 残留：约 153 个 `e2e*`/`hsk*`/`attr*`/`probe*`/`perf*` 等测试账号、9 个随机外部开放注册账号、13 个遗留 AI 员工账号，以及它们的 Stalwart 引擎账号、Magpie key、会话、令牌与审计噪声。
- 手工清理被迫分两阶段：先软删邮箱 + 入队 `mail_jobs('delete')` 并等邮件 reconciler 销毁 Stalwart 引擎账号，之后才能删账号（删账号会级联删除 `mailboxes` 与在途 `mail_jobs`，留下孤儿引擎账号）；再删账号、删审计、写一条汇总审计。

需求：把测试数据生成与清理做成第一等能力——可复用、事务化、声明式可配置、支持多账号/多步骤组合，完成后可自动清理。

## What Changes

1. **配置开关（fail-closed）**：`server/internal/config` 新增 `TEST_FIXTURES_ENABLED`（默认 false）、`TEST_FIXTURES_ALLOW_PRODUCTION`（默认 false）、`TEST_FIXTURES_TTL_MINUTES`（默认 60，范围 5–1440）、`TEST_FIXTURES_JANITOR_INTERVAL_SECONDS`（默认 60，范围 5–86400）；
   `HIVE_ENV=production` 且 `TEST_FIXTURES_ENABLED=true` 且未 `TEST_FIXTURES_ALLOW_PRODUCTION=true` 时**启动校验直接报错**。
   `deploy/hive/docker-compose.go.yml` 的 `api` 服务注入三个 env（默认关闭）；`deploy/hive/env.example` 与 `deploy/hive/README.md` 写明生产仅限有意为之的验收运行且必须走自动清理流程。
2. **迁移 0063**：`test_fixture_runs`（run 状态机 `active|cleaning|cleaned|failed`、`auto_cleanup`、`expires_at`、`cleaned_at`、`error`、`meta`）与 `test_fixture_accounts`（run 内 `account_key → account_id/username` 映射，account 删除级联）。Down 逆序删表。
3. **夹具引擎 `server/internal/testfixture`**：
   - 声明式 `Scenario`（JSON，严格未知字段拒绝）：`name`、`ttlMinutes`、`autoCleanup`、`accounts[]`、`steps[]`（上限 50 账号 / 200 步骤 / 256KiB）。
   - `Apply(ctx, pool, actor, scenario, opts)`：**单个 DB 事务**内依次创建声明账号并顺序执行步骤（`create_account`、`grant_capability`、`revoke_capability`、`set_attribute`、`create_api_token`、`create_mailbox`、`update_mailbox`、`set_mailbox_status`、`attach_agent`、`issue_attachment_token`、`reconcile_mail`、`revoke_api_token`、`revoke_attachment`）。任一步失败 **整轮回滚**（零残留账号/授权/run 行）。
   - 明文密码/令牌只在 `Apply` 返回值 `Handles` 中出现一次；DB 的 `meta`/审计/日志**绝不写入明文或哈希**。
   - `Cleanup(ctx, pool, mailSvc, actor, runID)`：幂等且并发安全（`UPDATE ... SET state='cleaning' WHERE state IN ('active','failed') RETURNING` 抢占）。两阶段：先软删邮箱 + 别名 + 入队 `mail_jobs('delete')`；配置了邮件服务时在有界循环内驱动 `ReconcileOnce` 直到本 run 邮箱的 delete 作业 `done`；**未确认引擎销毁前绝不删除账号/邮箱行**（返回可重试错误，run 保持 `cleaning`）；确认后再删账号（级联令牌/授权/属性/会话/挂靠等）、清理本 run 账号与目标相关的审计行并写**一条** `test_fixture.run.cleanup` 汇总审计，最后置 `cleaned`。无邮件服务/无 `provider_account_id` 的邮箱直接软删并直接删邮箱行与地址（无引擎账号可孤儿化）。
   - 后台 janitor `StartJanitor`（由 `hive serve` 在邮件 reconciler 旁启动，仅 fixtures 启用且 pool 非空时）：按间隔调用 `CleanupExpired`（清扫 `active|failed` + `auto_cleanup` + `expires_at < now()` 的 run，失败保留 `failed` 重试；ctx 取消即停）。
   - 测试助手 `AutoCleanup(t, ...)` 注册 `t.Cleanup`。
4. **管理 HTTP API**（`/api/admin/test-fixtures/*`，沿用 `/api/admin/*` 的 hive 受众 + internal human admin 门与 `requireAdminConsole`；`// hive-cli:ignore` 逐条标注）：
   - `POST /api/admin/test-fixtures/runs`（201，`Cache-Control: no-store`，返回 run + handles（一次性明文））
   - `GET /api/admin/test-fixtures/runs`（最近 50 条）
   - `GET /api/admin/test-fixtures/runs/{id}`（永不回显明文，只含 key/username/prefix）
   - `DELETE /api/admin/test-fixtures/runs/{id}`（清理，幂等；引擎删除未排空时 409 可重试）
   - `POST /api/admin/test-fixtures/cleanup-expired`（手动清扫）
   - 夹具关闭时以上端点一律 404 `E_NOT_FOUND`（路由始终注册，handler 内守卫，OpenAPI/CLI 契约稳定）。
   - 写审计：`test_fixture.run.create` / `test_fixture.run.cleanup` / `test_fixture.run.cleanup.fail`（仅 runId/name/计数，无明文）。
5. **QA JS 客户端与文档**：`qa/lib/test-fixtures.mjs`（`createRun` / `cleanupRun` / `withFixtures`（finally 必清理）/ `listRuns` / `cleanupExpired`；零新 npm 依赖；绝不打印密码/令牌，错误脱敏）；`qa/test-fixtures/cli.mjs` 独立 CLI；`qa/test-fixtures/scenarios/example-two-accounts.json` 对齐旧属性/交易 E2E（A/B 账号 + 邮箱 + API 令牌 + agent C 挂靠 A + 挂靠令牌）；`qa/test-fixtures/README.md`（开关、场景 schema/ops、事务语义、两阶段清理、TTL janitor、安全指引、旧脚本迁移）；`node:test` 用例。

## Capabilities

- `test-fixtures`（ADDED）：测试夹具配置开关、事务化生成、两阶段自动清理、TTL janitor、管理 API 与 QA 客户端契约。

## Non-Goals

- 不重写既有 httpapi 测试使用夹具（只在本包测试中证明可用）。
- 不做 Web 界面（管理后台页面后续按需再立）。
- 不为夹具创建 `orgs`/`pay_apps`/`pay_channels`（这些外键为 RESTRICT，夹具不生成；若被外部写入则清理以可读错误失败）。
- 不引入 YAML 场景解析（JSON 足够；严格未知字段拒绝）。

## Risks / Rollback

- 默认全关；关闭时端点 404。生产启用需双开关（`TEST_FIXTURES_ENABLED` + `TEST_FIXTURES_ALLOW_PRODUCTION`）且须设置合理 TTL。
- 回滚：关闭开关即可；迁移 0063 Down 删两张表。
- 并行 lane 冲突面：`config.go`、`cmd/hive/main.go`、`httpapi.Config`、`httpapi/cli_operations.go` 仅做最小追加式修改。
