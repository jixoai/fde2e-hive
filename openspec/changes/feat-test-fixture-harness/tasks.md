# Tasks: feat-test-fixture-harness

## S. 规格

- [x] S1 `openspec/changes/feat-test-fixture-harness/`：proposal + tasks + `specs/test-fixtures/spec.md`（ADDED 6 项需求）；`openspec validate feat-test-fixture-harness --strict` valid 0 issues

## C. 配置与部署

- [x] C1 `server/internal/config/config.go`：`TestFixtures{Enabled, AllowProduction, TTLMinutes, JanitorInterval}` 字段；`LoadFrom` 读取 `TEST_FIXTURES_ENABLED/ALLOW_PRODUCTION/TTL_MINUTES/JANITOR_INTERVAL_SECONDS`（默认 false/false/60/60，TTL 5–1440，间隔 5–86400）；`ValidateForServe` 在 `Enabled && Env=="production" && !AllowProduction` 时返回错误
- [x] C2 `server/internal/config/config_test.go`：默认值、范围错误、生产未允许报错、生产双开关通过
- [x] C3 `deploy/hive/docker-compose.go.yml`（`api` 服务注入三个 env 默认关闭）、`deploy/hive/env.example`、`deploy/hive/README.md`（明确警告：生产夹具仅用于有意为之的验收运行且必须自动清理）

## M. 迁移 0063

- [x] M1 `server/db/migrations/0063_test_fixture_runs.sql`：`test_fixture_runs` + `test_fixture_accounts` + 索引 + 可逆 Down
- [x] M2 `server/internal/db/migration_test_fixture_runs_test.go`：表/约束/默认值、账号删除级联、Down/Re-Up

## F. 夹具引擎 `server/internal/testfixture`

- [x] F1 场景解析（严格未知字段拒绝、上限 50 账号 / 200 步骤 / 256KiB）与校验
- [x] F2 `Apply`：单事务创建声明账号（argon2 密码、能力授权、可选邮箱身份）+ 顺序步骤（create_account/grant_capability/revoke_capability/set_attribute/create_api_token/create_mailbox/update_mailbox/set_mailbox_status/attach_agent/issue_attachment_token/reconcile_mail/revoke_api_token/revoke_attachment）；任一步失败整轮回滚；无明文入库；handles 一次性返回
- [x] F3 `Cleanup`：抢占 `cleaning`、两阶段（软删邮箱+delete 作业→有界驱动 `ReconcileOnce` 等 done→删账号→删审计+一条汇总审计→`cleaned`）；幂等/并发安全；无邮件服务路径
- [x] F4 `CleanupExpired` + `StartJanitor`（ctx 取消退出）
- [x] F5 `AutoCleanup` 测试助手（`t.Cleanup`）
- [x] F6 包测试：回滚、多账号多步骤、明文零残留、清理/幂等/并发、引擎未确认不删（关键安全）、janitor

## H. 管理 HTTP API

- [x] H1 `server/internal/httpapi/test_fixtures.go`：slice 注册（5 个操作，`// hive-cli:ignore`，`cli_operations.go` 映射 browser reason），关闭时 404 `E_NOT_FOUND`，`requireAdminConsole` + internal human admin，no-store，错误映射（400/409/422/503）
- [x] H2 写审计 `test_fixture.run.create` / `test_fixture.run.cleanup` / `test_fixture.run.cleanup.fail`；humanize 标签
- [x] H3 `httpapi.Config` 注入 `TestFixturesConfig`；`server/cmd/hive/main.go` 接线并启动 janitor；越权/令牌会话/外部账号/匿名为 403/401；集成测试

## Q. QA JS 客户端与文档

- [x] Q1 `qa/lib/test-fixtures.mjs`（createRun/cleanupRun/withFixtures/listRuns/cleanupExpired；脱敏）
- [x] Q2 `qa/test-fixtures/cli.mjs`、`scenarios/example-two-accounts.json`、`README.md`
- [x] Q3 `qa/test-fixtures/test-fixtures.test.mjs`（node:test，stub HTTP server）

## G. 门禁

- [x] G1 新库 `hive_lane_c_*`：`gofmt -l .`、`go vet ./...`、`go build ./...`、`go test -p 1 ./... -count=1`（含 `./internal/testfixture ./internal/httpapi ./internal/db ./internal/config ./internal/mail`）；结束 DROP DATABASE
- [x] G2 `spec emit` / `spec check` / `spec lint-cli`；`cli gen` / `gen --check` / `go test ./...`
- [x] G3 `node --check` + `node --test qa/test-fixtures/*.test.mjs`
- [x] G4 提交、推送分支、开 PR（不合并）

## R. 复核修复（PR #73 独立复核）

- [x] R1 P0-1：`mail.Service.ProcessMailboxJobs` 定向接口（仅按 mailboxIDs 驱动，绝不全量 ReconcileOnce）；Apply `reconcile_mail` 与 Cleanup 改用定向接口；Cleanup 删除账号前复检邮箱；测试：无邮箱 run 账号不被自动开通、无关真实账号不受影响、快照后新邮箱被复检拦截
- [x] R2 P1-1/P1-3：可重试失败 → `failed`+meta.retryable（janitor 重试）；终态失败 → `failed`+meta.terminal（janitor 不重试）；CleanupExpired 原子 SKIP LOCKED 领取 active/retryable-failed/stale-cleaning；每 run 至多一条 cleanup.fail 审计；测试：引擎失败→恢复后 janitor 清成功；终态失败重复 tick 不重试/不重复审计
- [x] R3 P1-2：JS 助手双 origin（accountsUrl 推导/显式；Cookie 按 host 分桶）+ CLI `--accounts-url`；node:test 覆盖生产两域拓扑（hive login 404 / account admin 404）
- [x] R4 P2：audit allowlist 补 `accounts`/`state`/`error`/`revoked` + /api/audit 读侧测试；scope 规则对等测试（httpapi parity test）
- [x] R5 P3：create_account status、TTL 5–1440 统一、AutoCleanup 注释、关闭态对所有调用方 404（提前 middleware 守卫）、迁移测试恒真断言删除、测试残留清理、历史邮箱审计清理、CLI/README/PR body 更新
