# Proposal: feat-testfixture-derived-attachment-token

## Why

生产快捷登录（`GET /api/agent-quick-access`）的挂靠令牌明文由令牌行 id +
`AUTH_SECRET` 经 `endpointcrypto.DeriveAgentQuickTokenKey` 派生的 HMAC 密钥确定性推导
（`hmac(key, "attachment-token\x00"+tokenID)` → `hive_` + base64url，48 字符）。
此前 testfixture 的 `issue_attachment_token` 仍生成随机明文（`newTokenPlaintext()`），
导致夹具签发的挂靠令牌会被 `ensureDerivedAttachmentTokenTx` 按 legacy 判定并轮换：
夹具返回给调用方的一次性明文随即失效，后续以该明文 `X-Hive-Token` 调用 `/api/auth/me`
得到 401（issue #76）。两条签发路径的语义不一致也会掩盖生产派生逻辑的回归。

## What Changes

1. 新增共享派生包 `server/internal/attachmenttoken`：
   - `Plaintext(key, tokenID)` = 现 `attachmentTokenPlaintext` 逐字节等价（HMAC-SHA256、
     `attachment-token\x00` label、`hive_` 前缀、base64url 无填充、48 字符）；
   - `PlaintextPrefix` / `PrefixLength` / `DeriveLabel` / `PlaintextLength` / `Prefix(plaintext)`。
2. httpapi 的 `attachmentTokenPlaintext` 改为薄封装调用共享包（保持既有单测语义，
   `agent_quick_access.go` 的 `createDerivedAttachmentTokenTx` / legacy 判定路径不变）。
3. testfixture `Options` 新增 `AttachmentTokenKey []byte`（文档注明启用 `TEST_FIXTURES`
   时必填）；`issue_attachment_token` 由 tokenID + 共享派生函数生成明文与 prefix，
   与生产同路径；key 缺失时在创建任何数据前返回 typed 配置错误（503 `E_UNAVAILABLE`），
   绝不静默回退随机明文；仍只一次性返回明文、绝不落库。
4. `/api/admin/test-fixtures/runs` 的 `testFixtureOptions` 把由 `AUTH_SECRET` 派生的
   快捷令牌密钥注入 `testfixture.Options.AttachmentTokenKey`（cleanup/janitor 复用
   Options，允许 key 为空）。
5. 回归测试：共享包单测；testfixture 单测（明文 == `attachmenttoken.Plaintext`、
   重复派生一致、审计/库中无明文、缺 key 报配置错误）；httpapi 集成（夹具创建账号 +
   挂靠 + 挂靠令牌 → 受托方 `GET /api/agent-quick-access` → 夹具明文 `X-Hive-Token`
   调 `/api/auth/me` 仍 200；修复前该断言为 401）。

## Impact

- `server/internal/attachmenttoken`（新增）、`server/internal/httpapi/agent_quick_access.go`、
  `server/internal/httpapi/test_fixtures.go`、`server/internal/testfixture/options.go`、
  `server/internal/testfixture/apply.go`，以及相关测试。
- 不改变 API 形状、OpenAPI 或前端；夹具令牌从随机明文变为确定性派生，修复快捷登录后
  夹具明文被轮换失效的语义差。

## Non-Goals

- 不改生产 `GET /api/agent-quick-access` 的 legacy 轮换/续期状态机（仍保留升级旧随机令牌）。
- 不给 `create_api_token`（自助 API 令牌）引入派生；它继续随机明文。
- 不做历史夹具令牌迁移（夹具运行本身就是临时数据，TTL 清理）。
