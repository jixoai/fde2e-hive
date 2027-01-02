# test-fixtures Specification (delta: feat-testfixture-derived-attachment-token)

## ADDED Requirements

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
