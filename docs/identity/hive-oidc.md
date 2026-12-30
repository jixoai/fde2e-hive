# Hive OIDC Provider 对接文档

Hive 是标准 **OpenID Connect Provider**（OIDC Core 1.0 + OAuth 2.1 + PKCE），供 Echo 及第三方
标准客户端一次性对接。issuer 固定在**统一登录中心 account.fde2e.com**（change
`hive-account-domains`，Alpha 零兼容一次性切换）：

```
https://account.fde2e.com
```

> 发布后 issuer 不可变。客户端应把 issuer 写进配置，不要在运行时推断。
> 旧 issuer `https://hive.fde2e.com` 已一次性切换并移除（`/.well-known/*` 与 `/oauth/*`
> 在 hive 域返回 410，不长期保留双 issuer）；旧 issuer 签发的 access/refresh/authorization
> code 在迁移时一次性吊销。
>> **Host 分流**：`account.fde2e.com` 承载 OIDC 协议端点、统一登录/注册/改密/找回/Passkey、
> `/cli/authorize` 与 `POST /api/cli/token`（`/api/admin/*` 在该域 404）；旧域
> `accounts.fde2e.com` 在 nginx 302 重定向到 `https://account.fde2e.com`（仅重定向，不服务端点）；
> `hive.fde2e.com` 是内部管理端（页面未登录由 SPA 渲染 Hive 登录页，点「使用 FDE2E 账户登录」
> 跳转 account 统一登录中心，`sso_code` 回跳换取 host-only 管理会话；`/api/auth/me`、
> `/api/auth/logout`、`/api/auth/password`、`/api/auth/sso/exchange`、`GET /api/oauth/consents`
> 保留，登录/注册/找回/Passkey 登录端点 404）。两域会话 Cookie 均为 host-only，不设
> `Domain=.fde2e.com`，管理会话经 accounts 登录后一次性 `sso_code` 换取。

协议由 `github.com/zitadel/oidc/v3/pkg/op` 实现（库负责签名、授权码状态机、PKCE、refresh
轮换、撤销/内省）；Hive 负责账号、会话、consent、审计与持久化。库选型理由见
`openspec/changes/feat-hive-oidc-provider/design.md`。

## 1. Discovery 与端点

| 端点 | URL |
|---|---|
| Discovery | `https://account.fde2e.com/.well-known/openid-configuration` |
| JWKS | `https://account.fde2e.com/.well-known/jwks.json` |
| Authorization | `https://account.fde2e.com/oauth/authorize` |
| Token | `https://account.fde2e.com/oauth/token` |
| Userinfo | `https://account.fde2e.com/oauth/userinfo` |
| Revocation | `https://account.fde2e.com/oauth/revoke` |
| Introspection | `https://account.fde2e.com/oauth/introspect` |
| RP-Initiated Logout | `https://account.fde2e.com/oauth/logout` |
| Consent 页面 | `https://account.fde2e.com/oauth/authorize/consent`（浏览器 SPA 路由） |

**CORS**：`chat-web` 等 `CHAT_CLIENT_ORIGINS` 白名单来源调用 `/oauth/token`、
`/oauth/userinfo`、`/oauth/revoke` 与 discovery 时，由 API 的 `chatCORSMiddleware`/
`originGuard` 返回精确 `Access-Control-Allow-Origin` 并处理 `OPTIONS` 预检；非白名单来源
不返回 `Access-Control-Allow-Origin`。nginx 原样透传 `Origin` 与响应头，不追加/覆盖 CORS。

**客户端 realm_scope**：`oidc_clients.realm_scope ∈ {internal, external, both}`（Echo 等内部
业务 `internal`；`chat-web` 为 `both`）。授权/刷新/换票/introspect 校验账号 realm 与
client `realm_scope` 匹配；不匹配拒绝并写审计。见 change `hive-account-domains`
`specs/oidc-provider/spec.md`。


Discovery 只声明真实实现的能力：

- `response_types_supported`: `["code"]`（不支持 implicit）
- `grant_types_supported`: `["authorization_code", "refresh_token"]`
- `code_challenge_methods_supported`: `["S256"]`
- `token_endpoint_auth_methods_supported`: `client_secret_basic`、`client_secret_post`、`none`
- `id_token_signing_alg_values_supported`: `RS256`、`ES256`
- `subject_types_supported`: `["public"]`
- `backchannel_logout_supported`: `true`
- `backchannel_logout_session_supported`: `true`（ID token 与 logout token 共享 `sid`）
- `claims_supported`: `sub`、`iss`、`aud`、`exp`、`iat`、`auth_time`、`nonce`、`name`、
  `preferred_username`、`email`、`email_verified`、`updated_at`

## 2. Scopes 与 claims

| Scope | 返回的 claims |
|---|---|
| `openid`（必选） | `sub`（= Hive 账号 UUID，**永不使用邮箱**） |
| `profile` | `name`（display_name）、`preferred_username`（username）、`updated_at` |
| `email` | `email`、`email_verified`（只取 `account_emails` 中 active 主邮箱；`verified_at` 非空才为 true） |
| `offline_access` | 额外签发 refresh token |

- `sub` 稳定且不可推断：它是 `accounts.id`，换邮箱/改用户名都不变。
- 没有 active 主邮箱时 `email`/`email_verified` 省略；邮箱被停用后新 token 不再断言该邮箱，
  旧 refresh token 使用即 `invalid_grant`。

## 3. 客户端注册

客户端**只能由管理员注册**（无动态注册）。两种形态：

- `public`：无 secret，强制 PKCE S256（Web/SPA、原生 App）。
- `confidential`：`client_secret_basic` 或 `client_secret_post`，PKCE 可选（推荐仍启用）。

### 3.1 CLI

```bash
# 注册 Echo Web（public，回跳精确匹配）
hive oauth clients create \
  --client-id echo-web \
  --name "Echo Web" \
  --kind public \
  --redirect-uri https://echo.fde2e.com/auth/callback \
  --post-logout-redirect-uri https://echo.fde2e.com/ \
  --scope openid --scope profile --scope email --scope offline_access

# 注册服务端（confidential，secret 只显示一次）
hive oauth clients create \
  --client-id echo-server \
  --name "Echo Server" \
  --kind confidential \
  --redirect-uri https://echo.fde2e.com/auth/callback \
  --scope openid --scope profile --scope email --scope offline_access \
  --secret-out ./echo-server.secret   # 0600 文件；不传则打印到 stderr

hive oauth clients list
hive oauth clients get echo-web
hive oauth clients update echo-web --redirect-uri https://echo.fde2e.com/auth/callback
hive oauth clients disable echo-web          # 立即拒绝新的 authorize/token
hive oauth clients rotate-secret echo-server --secret-out ./echo-server.secret
hive oauth consents revoke echo-web          # 当前账号撤销对该 client 的授权 + 令牌
```

### 3.2 curl（管理员 API）

```bash
hive api POST /api/admin/oauth/clients -d '{
  "clientId": "echo-web",
  "name": "Echo Web",
  "kind": "public",
  "redirectUris": ["https://echo.fde2e.com/auth/callback"],
  "postLogoutRedirectUris": ["https://echo.fde2e.com/"],
  "scopes": ["openid", "profile", "email", "offline_access"],
  "requirePkce": true
}'
```

- `client_id`：`^[a-z0-9][a-z0-9._-]{1,63}$`，全局唯一。
- `redirect_uris`：**精确字符串匹配**，不接受通配/前缀；必须是 https（本机回环可用 http）。
- `post_logout_redirect_uris`：RP-initiated logout 的允许回跳集合。
- `backchannel_logout_uri`：Back-Channel Logout 通知地址，精确匹配且必须 HTTPS；空表示不通知。
- `scopes`：`openid`/`profile`/`email`/`offline_access` 子集，`openid` 必选。
- secret 只在 create / rotate-secret 响应出现一次；读接口只返回 `hasSecret`。

### 3.3 Back-Channel Logout

适用于 public client（不能 introspect、也不应长期保存 refresh token）在账号被停用/改密/
撤销授权后快速失效本地会话。注册时给 client 配置：

```bash
hive oauth clients update echo-web \
  --backchannel-logout-uri https://echo.fde2e.com/v1/auth/oidc/hive/backchannel-logout
```

Hive 在以下时机向该 URI 异步 `POST application/x-www-form-urlencoded`，单字段
`logout_token=<JWT>`：

| 触发 | claims |
|---|---|
| 浏览器登出（`/api/auth/logout` 或 RP-initiated `/oauth/logout`） | `sub` + 当前会话 `sid` |
| 账号停用 / 管理员重置密码 / 用户改密 / 邮箱重置密码 | `sub`（终止该用户全部 RP 会话） |
| 用户撤销单个 client 授权 | `sub`（只通知该 client） |

校验要求：

1. 用 `jwks_uri` 按 JOSE header 的 `kid` 验签（`RS256`/`ES256`）；`typ` 为 `logout+jwt`。
2. 校验 `iss` = issuer、`aud` 含自己的 client_id、`iat` 新鲜（建议 ≤5 分钟）、`jti` 未见过（防重放）。
3. `events` 必须含 `http://schemas.openid.net/event/backchannel-logout`；不得含 `nonce`。
4. 有 `sid` 时只终止对应会话；只有 `sub` 时终止该 subject 的全部本地会话。

投递 5 秒超时，失败重试 3 次（指数退避）；3xx/4xx 不重试。Hive 写
`oauth.backchannel_logout` 审计（clientId/status/attempts/httpStatus，不含 token）。

## 4. PKCE 授权码时序

```
浏览器                 Hive OP                         你的应用后端/前端
  │  GET /oauth/authorize?response_type=code
  │      &client_id=...&redirect_uri=...&scope=openid profile email
  │      &state=...&nonce=...&code_challenge=S256(verifier)
  ├────────────────────►│
  │                     │ 校验 client/redirect/scope/PKCE
  │◄──302 /login?next=──┤ 未登录（登录后回 consent 页）
  │                     │
  │  GET /oauth/authorize/consent?request=...（已登录）
  │◄────────────────────┤ 同意页（scopes 逐项展示）
  │  POST /api/oauth/consent/{request} {decision:approve}
  ├────────────────────►│ 记录 consent + 绑定账号 + 单次 code（5 分钟）
  │◄──302 redirect_uri?code&state
  │                     │
  │  POST /oauth/token  │ grant_type=authorization_code, code, redirect_uri, code_verifier
  ├────────────────────►│ 校验 PKCE / 单次消费 / redirect 一致
  │◄──{access_token, id_token, refresh_token, expires_in}
  │                     │
  │  GET /oauth/userinfo (Authorization: Bearer access_token)
  ├────────────────────►│
  │◄──{sub, email, email_verified, name, preferred_username}
```

要点：

- 授权码 **5 分钟**、**单次消费**；并发兑换只有一个赢家，其余 `invalid_grant`。
- `state` 原样回跳（批准成功与 `access_denied` 拒绝都带）；`nonce` 注入 ID token，客户端必须校验。
- redirect_uri 不在注册列表 → 不重定向、直接 400（防开放重定向）。
- 已同意过且 scope 不变时，`authorize` 直接签发 code（不闪同意页）；`prompt=consent` 强制显示；
  `prompt=none` 无会话 → `login_required`，需同意 → `interaction_required`。
- `prompt=login` 或 `max_age` 超过会话认证时间时，即使用户已有 Hive 会话也会跳转 `/login`
  重新认证；返回时已剥离 interaction 参数，不会循环。`prompt=none` 与已过期认证同时出现时
  按规范返回 `login_required`，不强制交互。
- ID token 的 `auth_time` 是浏览器会话的登录时刻（不是签发 code 的时刻），客户端可用它实现
  `max_age` 判断。

## 5. Token 校验清单（客户端）

1. 用 discovery 的 `issuer` 校验 ID token 的 `iss`。
2. 用 `jwks_uri` 校验签名（`kid` + `RS256`/`ES256`），并缓存 JWKS（遵守 `Cache-Control`）。
3. 校验 `aud` 含自己的 client_id、`exp` 未过期、`nonce` 等于发起值（authorize 时设置的）。
4. 用 `sub` 作为用户主键（**不要**用 email 做主键；email 可变）。
5. 需要最新身份时调用 userinfo（Bearer access token）；access token 是不透明令牌，不要解析它。
6. refresh：`POST /oauth/token grant_type=refresh_token`。每次返回**新** refresh token，
   旧的立即失效（轮换）；把新值原子替换保存。

## 6. 错误码

OAuth 标准错误（HTTP 400 为主；`invalid_client` 为 401）：

| error | 场景 |
|---|---|
| `invalid_request` | 参数缺失/非法（含 PKCE 缺失、code 重放以外的格式问题） |
| `invalid_client` | client 不存在/停用，或 secret 错误 |
| `invalid_grant` | code 无效/过期/已用、refresh 已轮换/撤销、PKCE 校验失败 |
| `invalid_scope` | scope 不在客户端白名单，或缺 `openid` |
| `unauthorized_client` | response_type / grant 未被该客户端允许 |
| `access_denied` | 用户在同意页拒绝 |
| `login_required` | `prompt=none` 但没有会话 |
| `interaction_required` | `prompt=none` 但需要同意 |
| `server_error` | 服务端故障（不要当作 retry 后重放 code） |

userinfo 的失败按 RFC 6750 返回 401 + `WWW-Authenticate: Bearer error="invalid_token"`。
所有协议响应 `Cache-Control: no-store`。

## 7. 撤销与失效传播

| 动作 | 效果 |
|---|---|
| 用户改密（网页/邮箱重置/管理员重置初始密码） | 该账号全部 OIDC access/refresh 立即撤销 |
| 管理员封禁账号 | 同上，立即撤销 |
| 邮箱身份停用/换主邮箱 | 使用旧 refresh token → `invalid_grant`；新 token 不再断言旧邮箱 |
| 客户端停用（`disable`） | 新 authorize/token/refresh 立即拒绝；已发 access token 到期前仍有效 |
| 用户撤销授权（`hive oauth consents revoke` / `DELETE /api/oauth/consents/{clientId}`） | 删除 consent + 撤销该账号×client 的 access/refresh |
| RP-initiated logout | 清 Hive 会话 + 撤销该账号×client 的令牌（需 `id_token_hint` 或 `client_id`）；并向配置了 `backchannel_logout_uri` 的 client 发送 logout token |
| 客户端主动 revoke | `POST /oauth/revoke`，access/refresh 均可；未知 token 也返回 200（RFC 7009） |

introspect：只有 **confidential** 客户端可调用（Basic/POST 认证）；撤销后 `active=false`。

## 8. Echo 对接示例

### 8.1 Go（标准库 + go-oidc）

```go
package main

import (
	"context"
	"log"
	"net/http"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

func main() {
	ctx := context.Background()
	provider, err := oidc.NewProvider(ctx, "https://account.fde2e.com")
	if err != nil {
		log.Fatal(err)
	}

	cfg := &oauth2.Config{
		ClientID:     "echo-web",
		ClientSecret: "", // public client：留空 + PKCE
		RedirectURL:  "https://echo.fde2e.com/auth/callback",
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email", "offline_access"},
	}

	verifier := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})

	http.HandleFunc("/auth/login", func(w http.ResponseWriter, r *http.Request) {
		state := "..."           // 随机 + 存 cookie/session
		pkceVerifier := oauth2.GenerateVerifier()
		url := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(pkceVerifier))
		// 记录 pkceVerifier（服务端 session）
		http.Redirect(w, r, url, http.StatusFound)
	})

	http.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("state") != "..." { http.Error(w, "state mismatch", 400); return }
		if errCode := r.FormValue("error"); errCode != "" {
			http.Redirect(w, r, "/?error="+errCode, http.StatusFound)
			return
		}
		token, err := cfg.Exchange(r.Context(), r.FormValue("code"), oauth2.VerifierOption(pkceVerifier))
		if err != nil { http.Error(w, err.Error(), 400); return }
		rawID, ok := token.Extra("id_token").(string)
		if !ok { http.Error(w, "missing id_token", 400); return }
		idToken, err := verifier.Verify(r.Context(), rawID)
		if err != nil { http.Error(w, err.Error(), 401); return }
		var claims struct {
			Sub               string `json:"sub"`
			Email             string `json:"email"`
			EmailVerified     bool   `json:"email_verified"`
			Name              string `json:"name"`
			PreferredUsername string `json:"preferred_username"`
		}
		if err := idToken.Claims(&claims); err != nil { http.Error(w, err.Error(), 400); return }
		// 用 claims.Sub 建立 Echo 会话；email 仅作展示，不做主键。
		_, _ = w.Write([]byte("signed in as " + claims.PreferredUsername))
	})

	log.Fatal(http.ListenAndServe(":8080", nil))
}
```

### 8.2 TypeScript（openid-client v6 风格，fetch 版本）

```ts
// 只依赖标准 fetch；若用 openid-client，等价 API 为 discovery()/authorizationUrl()/callback()。
const ISSUER = "https://account.fde2e.com";
const CLIENT_ID = "echo-web";
const REDIRECT_URI = "https://echo.fde2e.com/auth/callback";

export async function startLogin() {
  const discovery = await (await fetch(`${ISSUER}/.well-known/openid-configuration`)).json();
  const verifier = randomVerifier(); // 43-128 位 base64url
  const challenge = base64url(await sha256(verifier));
  const state = randomState();
  // 把 verifier/state 存进 HttpOnly session
  const url = new URL(discovery.authorization_endpoint);
  url.search = new URLSearchParams({
    response_type: "code",
    client_id: CLIENT_ID,
    redirect_uri: REDIRECT_URI,
    scope: "openid profile email offline_access",
    state,
    code_challenge: challenge,
    code_challenge_method: "S256",
  }).toString();
  return url.toString();
}

export async function finishLogin(params: URLSearchParams, saved: { state: string; verifier: string }) {
  if (params.get("error")) throw new Error(params.get("error")!);
  if (params.get("state") !== saved.state) throw new Error("state mismatch");
  const res = await fetch(`${ISSUER}/oauth/token`, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      grant_type: "authorization_code",
      client_id: CLIENT_ID,
      code: params.get("code")!,
      redirect_uri: REDIRECT_URI,
      code_verifier: saved.verifier,
    }),
  });
  if (!res.ok) throw new Error(`${res.status}: ${await res.text()}`);
  return (await res.json()) as {
    access_token: string;
    id_token: string;
    refresh_token: string;
    expires_in: number;
    token_type: "Bearer";
  };
}
```

### 8.3 curl（联调最小闭环）

```bash
# 1) 浏览器打开（把 PKCE 换成你生成的）
open "https://account.fde2e.com/oauth/authorize?response_type=code&client_id=echo-web&redirect_uri=https%3A%2F%2Fecho.fde2e.com%2Fauth%2Fcallback&scope=openid%20profile%20email&state=xyz&nonce=n1&code_challenge=$CHALLENGE&code_challenge_method=S256"

# 2) 换票
curl -s https://account.fde2e.com/oauth/token \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  -d grant_type=authorization_code \
  -d client_id=echo-web \
  -d code="$CODE" \
  -d redirect_uri=https://echo.fde2e.com/auth/callback \
  -d code_verifier="$VERIFIER"

# 3) userinfo
curl -s https://account.fde2e.com/oauth/userinfo -H "Authorization: Bearer $ACCESS_TOKEN"

# 4) refresh
curl -s https://account.fde2e.com/oauth/token \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  -d grant_type=refresh_token -d client_id=echo-web -d refresh_token="$REFRESH_TOKEN"

# 5) revoke
curl -s https://account.fde2e.com/oauth/revoke \
  -d client_id=echo-web -d token="$ACCESS_TOKEN"
```

## 9. 设备 Key 边界（Echo E2EE）

OIDC 只解决「这个浏览器/服务是谁」；**不传输、不恢复、不托管 Echo 的端到端加密密钥**。

- Hive 不存储 Echo 的设备私钥/消息密钥；OIDC token 里没有任何密钥材料。
- Echo 设备密钥必须由 Echo 自己的设备配对/密钥备份机制管理；OIDC 登录成功只代表身份已确认。
- 换设备登录不会「恢复」旧设备的加密能力；Echo 需单独提示并走自己的密钥恢复流程。
- 不要把 Hive 的 `email`/`sub` 当作设备密钥派生的熵源（它们可枚举/可变，且会出现在日志与 token 中）。

## 10. 服务端配置（运维）

| 变量 | 说明 |
|---|---|
| `OIDC_ISSUER` | 默认 `https://account.fde2e.com`（change hive-account-domains 已切 accounts）；发布后不可变；MUST 等于 `ACCOUNTS_ORIGIN` |
| `ACCOUNTS_ORIGIN` / `HIVE_ORIGIN` | 统一登录中心与内部管理端 origin（默认 `https://account.fde2e.com` / `https://hive.fde2e.com`） |
| `WEBAUTHN_RP_ID` / `WEBAUTHN_RP_ORIGINS` | 默认由 `OIDC_ISSUER` 派生（`account.fde2e.com` / `https://account.fde2e.com`）；显式覆盖 MUST 指向 accounts 域而非 hive 域 |
| `OIDC_SIGNING_KEY` | 内联 PEM（RS256 或 ES256）；生产必须配置 |
| `OIDC_SIGNING_KEY_FILE` | 0600 PEM 文件（与内联二选一） |
| `OIDC_SIGNING_KEY_NEXT` / `..._NEXT_FILE` | 轮换用的下一把 key：只发布到 JWKS，不签发 |
| `OIDC_TOKEN_KEY` | opaque access token 加密密钥材料；空则回退 `AUTH_SECRET` |
| `OIDC_INSECURE_ISSUER` | development 才允许 http issuer |

`hive serve` 在非 development 环境缺签名密钥会**拒绝启动**（`ValidateForServe`）；
development 才允许无密钥运行（日志告警，端点保持 404）。`OIDC_ISSUER` 必须是绝对 URL、
不含 query/fragment；非 development 必须 https。

生成与轮换：

```bash
# RS256
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out oidc.pem
chmod 600 oidc.pem

# ES256
openssl ecparam -name prime256v1 -genkey -noout | openssl pkcs8 -topk8 -nocrypt -out oidc.pem
```

轮换步骤（双 key，零停机）：

1. 生成新 key，写入 `OIDC_SIGNING_KEY_NEXT`，重启：JWKS 同时发布新旧两把 key，仍用旧 key 签发。
2. 客户端刷新 JWKS（`kid` 新值可见）后，把 NEXT 提升为 `OIDC_SIGNING_KEY`，旧 key 作为 NEXT
   保留至少 `access token 有效期（10 分钟）+ ID token（5 分钟）`。
3. 移除 NEXT 并重启。已签发的旧 token 在有效期内仍可验签。

回滚：旧 key 仍是 NEXT 时直接换回；一旦移除 NEXT，旧 token 失效（客户端重新登录）。

`AUTH_SECRET` 只剩开发便利：生产请显式配置 `OIDC_TOKEN_KEY`，否则更换 AUTH_SECRET 会让所有
opaque access token 失效（refresh token 不受影响，可换新 access token）。

## 11. 故障排查

| 现象 | 排查 |
|---|---|
| 401 `invalid_client` | client 停用？secret 轮换后未更新？public client 却发了 secret？ |
| 404/410 on hive.fde2e.com `/.well-known/*` 或 `/oauth/*` | 预期行为：OIDC 已迁 accounts 域（旧端点按 Alpha 零兼容移除） |
| CORS 被拒 / 无 ACAO | 请求来源不在 `CHAT_CLIENT_ORIGINS`；或请求发到了错误主机（协议端点须走 accounts 域） |
| 400 `invalid_grant` | code 已用过/超 5 分钟；refresh 已被轮换；PKCE verifier 不匹配；账号被禁/邮箱停用 |
| 400 `invalid_scope` | 请求了未注册的 scope，或漏了 `openid` |
| 同意页 409 | 授权请求已被处理/过期（15 分钟）；回原应用重发 |
| ID token 验签失败 | JWKS 缓存过旧（轮换后）、`alg` 不支持、`iss` 不是配置的 issuer |
| userinfo 401 | access token 过期（10 分钟）/已撤销；账号被禁 |

审计事件（管理台可见）：`oauth.client.create/update/disable/rotate_secret`、
`oauth.authorize`、`oauth.authorize.deny`、`oauth.consent.approve/revoke`、`oauth.token`、
`oauth.refresh`。审计不含 token/secret/code 明文。
