# Design: feat-hive-oidc-provider

## 1. 库选型（spike 结论）

**选定：`github.com/zitadel/oidc/v3/pkg/op`（v3.53.2）。**

对照 `ory/fosite`：

| 维度 | zitadel/oidc `pkg/op` | ory/fosite |
|---|---|---|
| 定位 | 完整 OP 协议层（authorize/token/refresh/revoke/introspect/end_session/discovery/JWKS） | 可组合的 OAuth2 核心（handler 需自建） |
| 状态机 | 授权请求/授权码/refresh 轮换全部由库驱动，存储回调只落库 | 多数流程需要自行编排 handler 与 session |
| PKCE / nonce / redirect 校验 | 内建（`ValidateAuthReq*`、`AuthorizeCodeChallenge`） | 内建但 API 更散 |
| JWT/签名 | 内建 ID token / opaque access token 加解密（`Crypto`、`SignerFromKey`） | 需要自行接 go-jose |
| 风险 | 库锁定 op.Storage 接口形状；不直接暴露 discovery 文档控制 | handler 层自写面更大，容易漏校验 |

选择理由：本 change 的硬要求是「禁止手写 JWT/签名/授权码状态机」，`zitadel/oidc` 的
`op` 包把协议状态机全部封装，Hive 只需实现 `op.Storage`（数据库 + 审计 + 账号快照）。
fosite 在 handler 编排上仍需自写较大面积，安全评审成本更高。

版本固定 `v3.53.2`（go.mod 锁定）；升级前必须重跑互操作与负例测试。

## 2. 端点与挂载

issuer 固定 `https://hive.fde2e.com`（`OIDC_ISSUER`，发布后不可变；development 允许
http 以便本地/测试）。

Hive 的 chi 根路由直接挂载库导出的 handler（不复用库的 `CreateRouter`，避免其 discovery
把未实现的 implicit/JWT-bearer/device 能力写进元数据）：

| 端点 | 实现 |
|---|---|
| `GET /.well-known/openid-configuration` | Hive 自渲染（只声明真实能力；response_types 仅 `code`，grant 仅 `authorization_code`+`refresh_token`） |
| `GET /.well-known/jwks.json` | `op.Keys`（库 keyset） |
| `GET/POST /oauth/authorize` | `op.Authorize` + Hive 会话注入（可选 cookie 会话→绑账号） |
| `POST /oauth/token` | `op.Exchange`（code+PKCE、refresh 轮换） |
| `GET/POST /oauth/userinfo` | `op.Userinfo`（Bearer opaque access token） |
| `POST /oauth/revoke` | `op.Revoke` |
| `POST /oauth/introspect` | `op.Introspect`（client 认证；仅 access token 可内省） |
| `GET/POST /oauth/logout` | `op.EndSession` + Hive 会话清理（RP-Initiated Logout） |
| `GET /oauth/authorize/consent` | 前端 SPA 路由（登录后 consent 页） |
| `GET/POST /api/oauth/consent/{requestId}` | Hive huma API（browser-only）：读取/批准/拒绝 |

所有协议响应 `Cache-Control: no-store`；错误响应为 OAuth 标准 JSON
（`invalid_request` / `invalid_client` / `invalid_grant` / `access_denied` / `invalid_scope`），
库负责映射，Hive 不二次发明。

## 3. 数据模型（migration 0018）

- `oidc_clients`：client_id（唯一）、public/confidential、redirect_uris[]（精确匹配）、
  post_logout_redirect_uris[]、scopes[]（白名单 `openid/profile/email/offline_access`）、
  require_pkce（public 恒 true）、secret_hash（sha256 hex，仅 confidential）、disabled。
- `oidc_authorization_codes`：授权请求与授权码合一。请求存活 15 分钟；consent 通过后写
  单次 `code_hash` + 5 分钟 `code_expires_at`；`consumed_at` 做单次消费。`account_id`
  在登录前可为 NULL（登录后 consent 时原子绑定）。
- `oidc_access_tokens` / `oidc_refresh_tokens`：opaque token 的落库记录。access token 明文
  由库以 AES-256-GCM 加密（`tokenID:sub`），数据库只存 tokenID/账号/scope/期限；refresh
  token 只存 sha256 hex。`email_at_issue` 记录签发时主邮箱，用于邮箱停用传播。
- `oidc_consents`：账号×client 的 scope 授权记忆；撤销 = 删除并连带撤销 token。

索引：client_id 唯一；code_hash 部分唯一；refresh token_hash 唯一；过期清理索引；
账号×client 查询索引。迁移含 Down，全部 `IF EXISTS`。

## 4. 密钥

- `OIDC_SIGNING_KEY`（inline PEM）或 `OIDC_SIGNING_KEY_FILE`（0600 文件，读取时校验权限）。
  支持 RSA（RS256）与 EC P-256（ES256）；`kid` = RFC 7638 JWK thumbprint（sha256, base64url）。
- 未配置时：development 生成 ephemeral RSA-2048 并在日志告警；其它环境
  `ValidateForServe` 直接拒绝启动（防生产用易失密钥）。
- 轮换：新增 `OIDC_SIGNING_KEY_NEXT`（待启用）→ 双 key JWKS（旧 key 继续验签）→ 新 token
  用 NEXT 签发 → 观察 ≥ access+ID token 生命周期后移除旧 key。文档见
  `docs/identity/hive-oidc.md`。
- opaque access token 加密 key：`OIDC_TOKEN_KEY`（sha256 派生 32B）；未配置时由
  `AUTH_SECRET` 派生（换 AUTH_SECRET 会使 access token 失效，refresh token 仍由数据库校验）。

## 5. 登录、consent 与撤销

- `authorize` 未登录：库 302 到 `client.LoginURL(authReqID)`，Hive 返回
  `/oauth/authorize/consent?request=...`；SPA 守卫未登录时跳 `/login?next=<...>`（新增
  `next` 支持，只允许站内相对路径）。登录后回跳 consent 页。
- consent：首次/新增 scope 或 `prompt=consent` 显示；`prompt=none` 无会话 →
  `login_required`，有会话但缺 consent → `interaction_required`。批准 → 生成 256-bit code
  （只存 sha256）→ 302 回 client `redirect_uri?code&state`；拒绝 → `error=access_denied&state`。
- 授权请求/consent/code 的写操作与审计同事务（审计失败回滚）。
- 撤销：改密（含邮箱重置/管理员重置初密）与封禁在各自事务内调用
  `RevokeOIDCAccessTokensByAccount` / `RevokeOIDCRefreshTokensByAccount`；refresh/introspect/
  userinfo 每次请求再校验账号状态与 `email_at_issue` 仍是 active 主邮箱，故即便漏掉写路径，
  传播上界 = 下一次请求（≤5 分钟目标满足）。

## 6. claims 与 scope

`sub` = `accounts.id`（绝不使用邮箱）；`profile` → `name`=display_name、
`preferred_username`=username、`updated_at`；`email` → `email`/`email_verified` 只取
`account_emails` 中 `status=active AND is_primary` 的行，`email_verified` = `verified_at` 非空。
没有 active 主邮箱时省略 email claims。`openid` 必选；`offline_access` 才签发 refresh token。

## 7. 管理面与 CLI

- admin API：`/api/admin/oauth/clients`（list/create）、`/{clientId}`（get/patch）、
  `/{clientId}/disable`、`/{clientId}/rotate-secret`；secret 只在 create/rotate 响应出现一次。
- CLI：`hive oauth clients list|get|create|update|disable|rotate-secret`；默认 admin audience，
  破坏性操作带 `--yes`；一次性 secret 走 stderr/`--secret-out`（0600）。
- `GET/POST /api/oauth/consent/{requestId}` 为 browser-only 例外，CLI 不投影（写
  `hive-cli:ignore` 理由）。

## 8. 测试策略

- 单元（无 DB）：key 加载/kid、PKCE S256、scope 白名单、redirect 精确匹配、claims 构造、
  错误映射。
- 集成（`hive-dev-db`）：登录→authorize→consent→code→token→userinfo→introspect→refresh→
  revoke→logout；未登录、拒绝 consent。
- 负例：错误 verifier、redirect 不匹配、code 重放、client secret 错、封禁、停用 client、
  未登录 `prompt=none`。
- 并发：同 code 并发兑换只一个 200；同 refresh 并发轮换只一个 200。
- 互操作：`github.com/coreos/go-oidc/v3` 校验 discovery/JWKS/ID token 签名与 claims。

## 9. 明确不做

- 不做 implicit / device code / JWT-bearer / token exchange / DCR / SAML / SCIM。
- 不把 Hive 邮箱密码或 OIDC client secret 当作 Hive 登录凭据。
- OIDC 不恢复 Echo 端到端加密密钥（见文档「设备 Key 边界」）。
