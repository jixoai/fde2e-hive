# oidc-provider delta

## ADDED Requirements

### Requirement: chat-web 公共客户端接入

Hive SHALL 通过迁移种子提供公共 OIDC 客户端 `chat-web`（`name=FDE2E Chat`、`kind=public`、
`require_pkce=true`、scopes `openid profile`、redirect 精确匹配 `https://chat.fde2e.com/`、
`https://alpha-chat.fde2e.com/`、`http://localhost:8090/`、`http://127.0.0.1:8090/`）。
`/oauth/token` 与 discovery（及 userinfo/revoke）MUST 对 `CHAT_CLIENT_ORIGINS` 白名单来源
返回 CORS 头并响应 `OPTIONS` 预检；CSRF `originGuard` MUST 对 `/oauth/*` 的 POST 放行
chat origins。`/oauth/token` MUST 接受 `chat-web` 的 PKCE S256 授权码兑换（无 client secret）。

#### Scenario: chat-web 授权码 + PKCE 兑换
- GIVEN `chat-web` 公共客户端已 seed，浏览器以 PKCE S256 发起 authorize 并同意
- WHEN 从 `https://chat.fde2e.com` 跨域 `POST /oauth/token`（authorization_code + code + code_verifier）
- THEN 返回 access_token；响应带该来源 ACAO；OPTIONS 预检 204 带允许头

#### Scenario: 非白名单来源无 CORS 授权
- GIVEN 来源不在 `CHAT_CLIENT_ORIGINS`
- WHEN 跨域请求 `/oauth/token` 或 `/.well-known/openid-configuration`
- THEN 响应不包含 `Access-Control-Allow-Origin`
