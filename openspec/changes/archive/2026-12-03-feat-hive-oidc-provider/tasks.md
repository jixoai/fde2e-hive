# Tasks: feat-hive-oidc-provider

## 0. 协议 spike 与库选型

- [x] 0.1 spike `zitadel/oidc/v3/pkg/op` 与 `ory/fosite`，选一个并记录理由；禁止手写 JWT/签名/授权码状态机
- [x] 0.2 固定 issuer=`https://hive.fde2e.com`；discovery/JWKS 路径与 Hive 路由共存（huma/chi）验证
- [x] 0.3 确认 Hive session → OIDC authorize 的登录跳转（`/login?next=`）与 consent 页面形态

## 1. 数据与密钥

- [x] 1.1 migration：`oidc_clients`、`oidc_authorization_codes`、`oidc_access_tokens`、
  `oidc_refresh_tokens`、`oidc_consents`
- [x] 1.2 `oidc_clients`：public/confidential、redirect_uris、post_logout_redirect_uris、
  scopes、require_pkce、secret_hash、disabled；唯一 client_id
- [x] 1.3 签名密钥：`OIDC_SIGNING_KEY`（PEM，0600）或加密存储；`kid` 派生/JWKS；轮换说明
- [x] 1.4 迁移幂等、Down、index；不破坏现有表

## 2. Provider 端点

- [x] 2.1 `GET /.well-known/openid-configuration`（issuer/端点/alg/scopes/claims）
- [x] 2.2 `GET /.well-known/jwks.json`（kid/alg/use）
- [x] 2.3 `GET /oauth/authorize`：client/redirect/scope/state/nonce/PKCE 校验；未登录跳
  `/login?next=`；consent；code 302
- [x] 2.4 `POST /oauth/token`：authorization_code + PKCE；client_secret_basic/post；
  code 单次/过期/redirect 匹配；refresh_token 轮换
- [x] 2.5 `GET /oauth/userinfo`：Bearer access token；sub/email/email_verified/name/preferred_username
- [x] 2.6 `POST /oauth/revoke`、`POST /oauth/introspect`
- [x] 2.7 `GET /oauth/logout`：id_token_hint/state/post_logout_redirect_uri 校验；清 Hive session 可选
- [x] 2.8 错误响应符合 OAuth（invalid_request/invalid_client/invalid_grant/access_denied）

## 3. 账号/会话/撤销

- [x] 3.1 `sub`=accounts.id；email claims 只取 account_emails active/verified
- [x] 3.2 未登录 → 登录页 `next` 回跳；登录后继续 authorize
- [x] 3.3 consent 记录/撤销；拒绝授权
- [x] 3.4 改密/封禁/邮箱停用 → access/refresh 撤销；introspect active=false
- [x] 3.5 审计：授权/拒绝/换票/撤销/consent；不含 token/secret
- [x] 3.6 限流：authorize/token/revoke 按 client+IP；错误可读

## 4. 管理面/CLI

- [x] 4.1 admin API：clients list/get/create/update/disable/rotate-secret
- [x] 4.2 CLI `hive oauth clients ...`（默认 user/admin；authorize/consent browser-only）
- [x] 4.3 secret 只显示一次；disabled client 立即拒绝
- [x] 4.4 OpenAPI/`hive gen`/coverage/lint 全绿

## 5. 测试

- [x] 5.1 单元：PKCE S256、code 单次、state/nonce、redirect、client auth、claims、scope、token 过期/轮换
- [x] 5.2 集成：登录→authorize→consent→code→token→userinfo→refresh→revoke→introspect
- [x] 5.3 安全负例：错误 verifier、redirect 不匹配、code 重放、client secret 错、未登录、拒绝 consent、封禁/停用
- [x] 5.4 并发：同 code 并发兑换仅一个成功；refresh 并发轮换单赢家
- [x] 5.5 互操作：go-oidc、openid-client（TS）各跑一次 discovery/JWKS/ID token 校验
- [x] 5.6 OpenID conformance（authorization code + PKCE profile）或等价对照表

## 6. 文档

- [x] 6.1 `docs/identity/hive-oidc.md`：discovery/端点/scopes/claims/client 注册/PKCE 流程/
  token 校验/错误码/示例（curl、Go、TypeScript）/Echo 对接/设备 Key 边界
- [x] 6.2 `docs/identity/hive-oidc-conformance.md`：测试矩阵、命令、退出码、结果
- [x] 6.3 Echo issue #3 引用本 change 的 issuer/client/示例（已评论 issuer/端点/文档/设备 Key 边界）
- [x] 6.4 README/部署文档：env、密钥生成/轮换、备份、监控

## 7. 验证/收尾

- [x] 7.1 Go/CLI/Web/spec/OpenSpec 全绿
  - 独立安全复核完成：P0×1（机器凭据可代签 consent）与 P1×6 已全部修复并补回归测试；
    P2 已修 audit sink、请求单次消费、post_logout scheme、requestId 校验、PKCE method、
    max_age/prompt=login、auth_time、帧头。残余 P2（logout CSRF、disabled client 500、
    revoke hint、CORS）转入 hardening change。
  - 2026-12-03：`go test ./...`（临时 Postgres）、`go vet ./...`、`pnpm typecheck`、
    `pnpm test`、`pnpm api:spec:check`、`pnpm lint:cli` 全绿。
- [x] 7.2 生产验证：已完成 discovery/JWKS + 完整 code+PKCE/refresh/revoke E2E（smoke client）；
  Echo 真实 callback client 已注册 `echo-web` 并通过生产全链路（authorize→consent→code+PKCE
  →token→userinfo→revoke access/refresh→userinfo 401）；Echo 侧真实 callback/JIT 已验证，
  Echo #3 已关闭（2026-12-03）。
- [x] 7.3 子仓已推送 main；主仓指针已更新；安全复核已完成，进入 archive
