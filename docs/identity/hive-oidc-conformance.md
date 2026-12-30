# Hive OIDC Conformance

测试矩阵、命令、退出码与结果（change `feat-hive-oidc-provider`）。

测试日期：2026-12-02 · 分支 `feat/hive-oidc-provider` · Go 1.26.4

## 环境

| 项 | 值 |
|---|---|
| 测试库 | 本机 PostgreSQL 18（127.0.0.1:15432，原 `hive-dev-db` 容器）→ `postgres://hive:hive@127.0.0.1:15432/hive_go_dev` |
| 迁移 | 已应用到 `0018_oidc_provider` |
| issuer（测试） | `http://127.0.0.1:<ephemeral>`（`op.WithAllowInsecure`，测试专用） |
| issuer（生产） | `https://account.fde2e.com`（`OIDC_ISSUER`；change hive-account-domains 已切 accounts） |
| 签名 | 测试用 ephemeral RSA-2048；生产 PEM（RS256/ES256） |

测试库不可达时集成测试 `skip`；显式设置 `TEST_DATABASE_URL` 时不可达为 `fail`（fail-closed）。

## 1. 命令与退出码

| 套件 | 命令 | 退出码 | 结果 |
|---|---|---|---|
| OIDC 单元 | `cd server && go test ./internal/oidc/ -count=1` | 0 | PASS |
| OIDC 集成/负例/并发/互操作 | `cd server && go test ./internal/httpapi/ -run 'TestOIDC' -count=1` | 0 | PASS |
| 服务端全量 | `cd server && go test ./... -count=1` | 0 | PASS |
| CLI 契约（覆盖/漂移/命令解析） | `cd cli && go test ./internal/cmd/ -count=1` | 0 | PASS |
| CLI 全量 | `cd cli && go test ./... -count=1` | 0 | PASS |
| OpenAPI 漂移 | `cd server && go run ./cmd/hive spec check` | 0 | `spec check: OK` |
| CLI 生成物漂移 | `cd cli && go run . gen --check` | 0 | `gen check: OK` |
| Web 单测 | `cd apps/web && pnpm test` | 0 | 513 passed |
| Web 类型 | `cd apps/web && pnpm typecheck` | 0 | clean |
| 静态检查 | `cd server && go vet ./...` | 0 | clean |

## 2. 单元测试（`server/internal/oidc`）

| 用例 | 覆盖 |
|---|---|
| `TestParsePEMKeysRSAAndEC` | PEM 解析、RS256/ES256、kid 为 base64url 的 RFC 7638 thumbprint |
| `TestKeySetPublishesNextKey` | 轮换双 key：JWKS 两把、active 仍唯一签发、kid 不重复、`use=sig` |
| `TestParsePEMRejectsUnsupported` | 非 PEM / 尾随数据 / 公钥 / 证书均拒绝 |
| `TestParsePEMRejectsSmallRSA` | 1024-bit RSA 拒绝 |
| `TestLoadKeyFileRequires0600` | 0644 拒绝、0600 接受 |
| `TestNewEphemeralKey` | 开发密钥生成 |
| `TestTokenCipherKey` | 32 字节派生、OIDC_TOKEN_KEY 优先、AUTH_SECRET 回退、空材料报错 |
| `TestHashSecretHexIsSha256` | 只存 64 位小写 hex，不含明文 |
| `TestNewClientSecretEntropy` | 每次不同、>=256-bit base64url |
| `TestFilterScopes` | scope 白名单/去重/顺序 |
| `TestNormalizeClientInput` | redirect 精确、http 非回环拒绝、fragment 拒绝、未知 scope、缺 openid、kind、空 name；public 强制 PKCE |
| `TestValidateClientID` | 字符集/大小写/长度/路径字符 |
| `TestCodeChallengeS256Verification` | PKCE S256 正确/错误/空 verifier |
| `TestDiscoveryMatchesIssuer` | 8 个端点绝对 URL、response_types 仅 code、grant 仅 code+refresh、alg/scope 与实现一致 |
| `TestValidateNextPath` | `/login?next=` 只接受同源绝对路径（拒 `https://`、`//`、`javascript:`、CRLF）；与 web `safeNextPath` 同规则 |

## 3. 集成与互操作（`server/internal/httpapi`，真实 Postgres + httptest）

### 3.1 端到端

`TestOIDCPKCEFullFlow`：未登录 authorize → `/oauth/authorize/consent` → 登录 → consent 视图 →
approve → `code`+`state` → token（code+PKCE）→ **go-oidc 校验 discovery/JWKS/ID token 签名与
claims（sub=accounts.id、email、email_verified、nonce、preferred_username）** → userinfo →
introspect（public 401；confidential active=true、sub/client_id 正确）→ refresh 轮换 →
旧 refresh 重放 `invalid_grant` → revoke → userinfo 401 → RP logout 302 + 清 cookie。

### 3.2 负例

`TestOIDCNegativeCases`：

| 子用例 | 断言 |
|---|---|
| `redirect_uri_mismatch` | 400 且不重定向到未注册 URI |
| `code_replay` | 第二次 400 `invalid_grant` |
| `wrong_verifier` | 400 客户端错误（`invalid_grant`/`invalid_request`），非 5xx |
| `missing_pkce_for_public_client` | 302 error redirect（`invalid_request`） |
| `unknown_client` | 400（不重定向） |
| `client_secret_wrong` | 401 `invalid_client` |
| `confidential_client_happy_path_uses_basic_auth` | Basic 认证换票 + introspect active |
| `deny_consent` | `error=access_denied&state=` 回跳、无 code、票据未被消费（之后仍可 approve） |
| `prompt_none_without_session` | 302 `login_required` |

补充负例：

| 用例 | 断言 |
|---|---|
| `TestOIDCRejectsPKCEPlain` | `code_challenge_method=plain` 被 `invalid_request` 拒绝、不发 code（只支持 S256） |
| `TestOIDCRateLimitedEndpoints` | 同一 client+IP 连续 40 次 token 请求出现 429 + `Retry-After`（默认 120/min, burst 10） |

### 3.3 并发

| 用例 | 断言 |
|---|---|
| `TestOIDCConcurrentCodeExchangeSingleWinner` | 8 并发兑换同一 code：恰好 1 个 200 |
| `TestOIDCConcurrentRefreshSingleWinner` | 8 并发 refresh 同一 token：恰好 1 个 200 |

并发赢家由数据库条件更新保证（`ConsumeOIDCAuthorizationByCodeHash` /
`ConsumeOIDCRefreshTokenForRotation`），非应用内锁。

### 3.4 撤销传播

| 用例 | 断言 |
|---|---|
| `TestOIDCBanRevokesTokens` | 封禁后 userinfo 401、refresh 400、refresh 行 `revoked_reason=account_banned` |
| `TestOIDCEmailRevocationPropagation` | 停用主邮箱后新 ID token 不含 email / email_verified，旧 refresh 400 |
| `TestOIDCRateLimiterBurstAndRefill` / `...KeyIsolation` / `...SweepsIdleKeys` / `...Defaults` | 令牌桶 burst/补充、client+IP 分桶隔离、空闲键清理（map 有界）、默认预算 |
| `TestOIDCPKCEFullFlow`（revoke 段） | 撤销 access token 后 userinfo 401 |
| 改密/邮箱重置/管理员重置初密 | `oidc.RevokeAccountTokens` 在各自事务内撤销（代码路径 + 现有账号测试回归） |

## 4. 互操作性对照

| 项 | 方式 | 结果 |
|---|---|---|
| Discovery | `coreos/go-oidc` `NewProvider`（issuer 严格匹配） | PASS |
| JWKS + ID token 验签 | `provider.Verifier(...).Verify`（RS256） | PASS |
| claims 语义 | `sub`=账号 UUID、`nonce` 回显、`email_verified` 随身份状态 | PASS |
| userinfo Bearer | 直连 `GET /oauth/userinfo` | PASS |
| 标准错误码 | `invalid_grant`/`invalid_client`/`invalid_request`/`access_denied`/`login_required` | PASS |
| TS 客户端 | 文档提供 `openid-client` 风格示例（未在本仓跑 TS e2e） | 文档级 |

未跑 OpenID Foundation 官方 conformance suite（需要公网 issuer 与 hosted runner）。本表即
等价对照：覆盖 authorization code + PKCE profile 的核心断言（redirect 精确、PKCE、单次 code、
refresh 轮换、nonce、state、RP logout）。

## 5. 已知限制（非缺陷）

- 不支持 implicit / device code / JWT-bearer / token exchange / DCR / SAML / SCIM（discovery
  不声明，请求被拒）。
- public client 不能调用 introspect（RFC 7662 要求 client 认证）。
- 客户端停用只拒绝新授权/换票；已签发 access token 到期前仍有效（10 分钟上界）。
- JWKS 缓存：客户端应遵守 300s `Cache-Control` 并在 `kid` 未知时重新拉取。

## 6. 复跑记录（2026-12-02）

```
cd server && go test ./internal/oidc/ -count=1                 → exit 0 (15 tests + subtests)
cd server && go test ./internal/httpapi/ -run 'TestOIDC' -count=1 → exit 0 (8 tests + 9 subtests)
cd server && go test ./internal/httpapi/ -run TestOIDCRateLimit -count=1 → exit 0 (4 tests)
cd server && go test ./... -count=1                            → exit 0 (all packages)
cd cli && go test ./... -count=1                               → exit 0
cd server && go run ./cmd/hive spec check                      → exit 0 ("spec check: OK")
cd cli && go run . gen --check                                 → exit 0 ("gen check: OK")
cd apps/web && pnpm typecheck                                  → exit 0
cd apps/web && pnpm test                                       → exit 0 (513 passed)
```

## 7. 生产验证（2026-12-02，tag `go-202612022200`）

| 检查 | 结果 |
|---|---|
| `GET /.well-known/openid-configuration` | 200；issuer `https://hive.fde2e.com`；`S256`；scopes `openid profile email offline_access` |
| `GET /.well-known/jwks.json` | 200；1 个 RS256 key |
| admin 注册 public client `smoke*` | 200 |
| authorize（已登录、无 consent） | 302 到 `/oauth/authorize/consent?request=...` |
| consent GET/POST approve | 200；回跳带 `code` + 原 `state` |
| code + PKCE token | 200；ID token `iss/aud/sub/email/email_verified/preferred_username/nonce` 正确 |
| userinfo | 200；sub/email/name/preferred_username 正确 |
| refresh_token 轮换 | 200；旧 refresh 重放 400 |
| code 重放 / 错误 verifier / redirect mismatch | 400 |
| revoke 后 userinfo | 401 |

测试 client 使用 `https://hive.fde2e.com/oauth/smoke-callback`，未保存任何 token/secret。
Echo 正式 callback client 待 Echo 侧提供 redirect URI 后补一条生产记录。

## 8. 安全复核修复（2026-12-03）

独立安全复核结论：P0×1（机器凭据可代签 consent）、P1×6、P2×12。已修复项与回归测试：

| 问题 | 修复 | 回归 |
|---|---|---|
| 机器凭据可调用 consent GET/POST | 浏览器会话专属，机器凭据 403 | `TestOIDCConsentRejectsMachineCredentials` |
| 客户端可申请未注册 scope | authorize 按 client allowlist 拒绝 | `TestOIDCClientScopeAllowlistEnforced` |
| PAT 可管理 OIDC client | 管理面仅接受浏览器管理员会话 | `TestOIDCAdminClientManagementRejectsSelfServicePAT` |
| loopback 动态端口被拒 | native 客户端按 path/query 匹配已注册 loopback | `TestOIDCNativeLoopbackDynamicPort` |
| `prompt=login`/`max_age` 被忽略 | 强制经 `/login?next=` 重新认证；`auth_time` 取会话登录时刻 | `TestOIDCPromptLoginAndMaxAge` |
| 管理员改密不撤销 OIDC token | 改密事务内撤销 access/refresh | `TestOIDCBanRevokesTokens` 同类路径 |
| 限流桶被随机 client_id 灌满 | 只对已注册 client 建桶 | `TestOIDCRateLimitedEndpoints` |
| audit sink 未接入 / 请求行未消费 / post_logout scheme / PKCE method | 逐项修复 | 既有 OIDC 套件 |

复跑（临时 Postgres 15433）：`go test ./... -count=1`、`go vet ./...`、`pnpm typecheck`、
`pnpm test`、`pnpm api:spec:check`、`pnpm lint:cli` 全部 exit 0。
