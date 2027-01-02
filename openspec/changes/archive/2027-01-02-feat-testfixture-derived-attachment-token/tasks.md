# Tasks: feat-testfixture-derived-attachment-token

## S. 规格

- [x] S1 `openspec/changes/feat-testfixture-derived-attachment-token/`：proposal + tasks + `specs/test-fixtures/spec.md` 增量（夹具挂靠令牌 MUST 与生产同路径派生、key 由启用方注入、缺失报 typed 配置错误、明文仅一次性回显）；`openspec validate feat-testfixture-derived-attachment-token --strict` 0 issue

## P. 共享派生包

- [x] P1 新建 `server/internal/attachmenttoken`：`Plaintext(key, tokenID)` 逐字节等价现 `attachmentTokenPlaintext`；常量 `PlaintextPrefix="hive_"`、`PrefixLength=12`、`DeriveLabel="attachment-token\x00"`、`PlaintextLength=48`；`Prefix(plaintext)`
- [x] P2 `attachmenttoken_test.go`：确定性、不同 id 不同明文、48 字符/前缀形状、独立 HMAC 期望值、不同 key 不同明文、label 绑定、短输入安全
- [x] P3 `httpapi/agent_quick_access.go` 的 `attachmentTokenPlaintext` 改为薄封装调用共享包；`agent_quick_access_unit_test.go` 只引用共享 `DeriveLabel`

## F. testfixture 注入 key

- [x] F1 `testfixture.Options` 新增 `AttachmentTokenKey []byte`（注释：含 `issue_attachment_token` 时必填；cleanup/janitor 可空）
- [x] F2 `Apply` 前置检查：场景含 `issue_attachment_token` 且 key 为空时，在写任何 run/账号之前返回 typed 配置错误 `503 E_UNAVAILABLE`（`attachmentTokenKeyMissing`），不静默随机
- [x] F3 `issueAttachmentToken`：应用侧生成 tokenID 后 `attachmenttoken.Plaintext(key, tokenID)` + `attachmenttoken.Prefix`；仍只一次性回显明文、库中只存 sha256 hash 与 non-secret prefix
- [x] F4 `testfixture_test.go`：更新多步骤测试传 `AttachmentTokenKey` 并断言 `handles` 明文 == `attachmenttoken.Plaintext(key, id)`；新增 `TestIssueAttachmentTokenDerivedAndRequiresKey`（缺 key 报配置错误 + 无残留；同 key 重复派生一致；审计仅 tokenId/tokenPrefix；无明文落库）

## H. Admin API 接线与集成回归

- [x] H1 `httpapi/test_fixtures.go` 的 `testFixtureOptions` 用 `endpointcrypto.DeriveAgentQuickTokenKey(a.cfg.AuthSecret)` 注入 `AttachmentTokenKey`（AUTH_SECRET 过短/缺失时留空，由引擎报配置错误）
- [x] H2 `httpapi/test_fixtures_derived_token_test.go`：夹具创建 mentor + agent + attach + issue_attachment_token → mentor 会话 `GET /api/agent-quick-access` → 断言返回同一明文、无 legacy rotate 审计 → 夹具明文 `X-Hive-Token` 调 `/api/auth/me` 返回 200 → 清理成功（修复前该测试在 401 失败）

## G. 门禁

- [x] G1 `gofmt -l server/internal` 空、`go build ./...`、`go vet` 相关包
- [x] G2 全新测试库 `hive_fixture_derived_<epoch>`（`CREATE DATABASE` → `TEST_DATABASE_URL` 跑 `./internal/testfixture ./internal/httpapi -run 'TestApply|TestAgentQuickAccess|TestTestFixtures'` → `DROP DATABASE ... WITH (FORCE)` 留证）
- [x] G3 `openspec validate feat-testfixture-derived-attachment-token --strict`、`git diff --check`
- [x] G4 PR-ready 分支提交（不 push/merge），trailer `🤖jixoai/fde2e-hive@loch48⌨️`
