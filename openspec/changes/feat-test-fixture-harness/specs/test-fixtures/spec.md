# test-fixtures Specification

## Purpose

测试夹具引擎（Shift-Left）：声明式场景事务化生成多账号与多步骤测试数据，完成后两阶段自动清理（含邮件引擎账号），配合 TTL janitor 与管理 API，避免一次性 E2E 脚本在库中留下孤儿账号、邮箱与审计噪声。

## ADDED Requirements

### Requirement: 测试夹具配置开关 fail-closed

服务 SHALL 读取 `TEST_FIXTURES_ENABLED`（默认 false）、`TEST_FIXTURES_ALLOW_PRODUCTION`（默认 false）、`TEST_FIXTURES_TTL_MINUTES`（默认 60，范围 5–1440）、`TEST_FIXTURES_JANITOR_INTERVAL_SECONDS`（默认 60，范围 5–86400）。当 `TEST_FIXTURES_ENABLED=true` 且 `HIVE_ENV=production` 且 `TEST_FIXTURES_ALLOW_PRODUCTION!=true` 时，配置校验 MUST 返回错误使启动失败。夹具关闭时，所有夹具端点 MUST 返回 404 `E_NOT_FOUND`。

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

- **WHEN** 管理员会话调用 `POST /api/admin/test-fixtures/runs` 且 `TEST_FIXTURES_ENABLED=false`
- **THEN** 返回 404 `E_NOT_FOUND`，不创建任何账号

### Requirement: 夹具声明式场景与事务化生成

引擎 SHALL 解析 JSON 场景（`name`、`ttlMinutes`、`autoCleanup`、`accounts[]`、`steps[]`），严格拒绝未知字段；MUST 限制账号数 ≤50、步骤数 ≤200、请求体 ≤256KiB。`Apply` MUST 在单个数据库事务内先按声明顺序创建账号，再按顺序执行步骤；任一步失败 MUST 回滚整轮，不残留账号、授权、邮箱、令牌或 run 行。

#### Scenario: 失败步骤整轮回滚

- **WHEN** 场景包含一个先 `create_account` 后引用不存在能力的 `grant_capability`
- **THEN** `Apply` 返回可读错误，数据库中该轮账号、授权与 `test_fixture_runs` 行均为 0 条

#### Scenario: 未知字段被拒

- **WHEN** 场景 JSON 含未知顶层或步骤字段（如 `accuonts`）
- **THEN** 解析失败并返回校验错误（HTTP 400 `E_VALIDATION`）

#### Scenario: 多账号多步骤组合

- **WHEN** 场景创建内部人类账号 A、B 与 AI 员工 C，授予能力、写属性、签 API 令牌、建邮箱、挂靠 C 给 A 并签挂靠令牌
- **THEN** 全部成功；handles 返回全部账号（含一次性密码）与令牌明文，数据库行与既有管理 API 语义一致

### Requirement: 密钥仅一次性回显

生成的密码与 API 令牌明文/挂靠令牌明文 MUST 只在 `Apply` 返回值（HTTP 响应 handles）中出现一次；`test_fixture_runs.spec/meta`、`test_fixture_accounts`、`audit_events`、日志 MUST NOT 包含任何密码或令牌明文/哈希，只允许非敏感元数据（key、username、前缀、id）。

#### Scenario: 库中无明文

- **WHEN** 生成并检查 `test_fixture_runs`、审计行与表数据
- **THEN** 任何字段都不包含响应 handles 中的密码或令牌明文

### Requirement: 两阶段自动清理（邮件引擎安全）

`Cleanup` SHALL 幂等且并发安全：先以条件 `UPDATE` 将 run 置为 `cleaning` 抢占；已 `cleaned` 时返回成功且删除计数为 0。对每个本 run 邮箱 MUST 软删邮箱与别名并入队 `mail_jobs('delete')`；若配置邮件服务 MUST 在有界循环内驱动 `ReconcileOnce` 直到 delete 作业 `done`，尚未确认引擎账号销毁前 MUST NOT 删除账号或邮箱行，返回可重试错误且 run 保持 `cleaning`。确认后 MUST 删除 run 账号（级联令牌/授权/属性/会话/挂靠），删除本 run 相关审计行并写入一条 `test_fixture.run.cleanup` 汇总审计（无明文），并置 `cleaned`。

#### Scenario: 引擎删除未确认不删账号

- **WHEN** 邮箱已有 `provider_account_id` 且 delete 作业未完成
- **THEN** 清理返回可重试错误，run 保持 `cleaning`，账号与邮箱行仍存在

#### Scenario: 作业完成后重试成功

- **WHEN** delete 作业被处理为 `done` 后再次清理
- **THEN** 返回成功，账号与令牌级联删除，审计只留一条汇总事实，run 状态为 `cleaned`

#### Scenario: 二次清理幂等

- **WHEN** 对已 `cleaned` 的 run 再次调用删除
- **THEN** 返回 200 成功，`accountsDeleted=0`，不新增汇总审计

#### Scenario: 并发清理不重复审计

- **WHEN** 两个请求同时清理同一 run
- **THEN** 只有一方执行清理，另一方等待或得到已完成结果，错误为 0 且汇总审计仅一条

#### Scenario: 无邮件服务时直接清理

- **WHEN** 邮件服务未配置且邮箱无引擎账号
- **THEN** 邮箱行与地址被清理且不阻塞，账号级联删除成功

### Requirement: TTL janitor 自动清理

夹具启用时后台 janitor SHALL 每隔 `TEST_FIXTURES_JANITOR_INTERVAL_SECONDS` 调用 `CleanupExpired`，挑选 `state IN ('active','failed')`、`auto_cleanup=true`、`expires_at < now()` 的 run 逐个清理；单个失败记录日志并保持 `failed` 供重试，MUST NOT 影响非夹具账号。`StartJanitor` MUST 在 ctx 取消时退出。

#### Scenario: 过期 run 被清扫

- **WHEN** 存在过期且 `auto_cleanup=true` 的 run
- **THEN** `CleanupExpired` 清理其账号并返回计数，真实账号不受影响

#### Scenario: 不清理未过期或非自动清理 run

- **WHEN** run 未过期或 `auto_cleanup=false`
- **THEN** `CleanupExpired` 跳过它

### Requirement: 管理 HTTP API 与权限门

夹具端点 MUST 位于 `/api/admin/test-fixtures/*` 并沿用 `/api/admin/*` 的 hive 受众 + internal human admin 门与 `requireAdminConsole`。`POST /runs` 201 返回 run 与 handles（`Cache-Control: no-store`）；`GET /runs` 返回最近 50 条；`GET /runs/{id}` 永不含明文；`DELETE /runs/{id}` 返回清理计数，引擎未排空返回 409 可重试；`POST /cleanup-expired` 返回计数。写审计 `test_fixture.run.create` 与 `test_fixture.run.cleanup`/`.cleanup.fail`。

#### Scenario: 匿名与越权被拒

- **WHEN** 匿名、外部账号、令牌会话或非管理员令牌访问夹具端点
- **THEN** 匿名 401，其余 403（或按既有管理门语义拒绝），不产生任何夹具数据

#### Scenario: 创建与清理审计

- **WHEN** 管理员创建 run 后清理
- **THEN** 存在 `test_fixture.run.create` 与一条 `test_fixture.run.cleanup` 审计，meta 含 runId 与计数，不含明文

### Requirement: QA JS 客户端（Shift-Left）

`qa/lib/test-fixtures.mjs` SHALL 提供 `createRun`、`cleanupRun`、`withFixtures`、`listRuns`、`cleanupExpired`（无新 npm 依赖，使用内置 fetch）：`withFixtures` MUST 在 `finally` 中清理并在清理失败时重新抛出；助手 MUST NOT 打印密码或令牌，错误信息 MUST 脱敏。`qa/test-fixtures/cli.mjs` SHALL 支持 `--scenario`、`--cleanup`、`--list`、`--cleanup-expired`、`--base-url`、`--env-file`、`--reveal-secrets`。

#### Scenario: withFixtures 异常时仍清理

- **WHEN** 回调抛出错误
- **THEN** 助手仍调用清理接口，然后重新抛出原错误；清理失败时抛出清理错误

#### Scenario: 错误信息脱敏

- **WHEN** 创建 run 的响应包含一次性密码或令牌
- **THEN** 助手日志/错误文本不包含这些值，除非显式 `--reveal-secrets`
