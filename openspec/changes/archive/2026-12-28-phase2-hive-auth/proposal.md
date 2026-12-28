# phase2-hive-auth

## Why

Owner 2026-12-28 第二阶段 Auth 要求：

1. 账号分两类：`kind='user'` 普通用户（默认登录模式，没有邮箱等能力，只做基本应用登录），
   `personal/sub` 企业账号（现「账号管理」面）。`/api/auth/login` 需要按 `loginType` 区分，
   普通用户不再走邮箱验证码/找回密码。
2. chat.fde2e.com 不再在 chat 页面直接输密码登录，改走 Hive OIDC 授权（公共客户端 `chat-web`，
   PKCE S256），chat 站点用 OIDC access token 经 `/api/chat/auth/oidc/exchange` 换 chat Bearer。
3. WebAuthn / Passkeys：Owner 裁决「用 WebAuthn」并追问可信设备管理；范围确定为**仅账号安全页
   Passkey 凭据管理**（列表/命名/最后使用/删除/备份状态），不做 trusted_devices/会话设备表、
   不做二维码/device code；personal/sub/user 两类账号都支持 Passkey 注册与登录。

## What Changes

1. **双模式登录**：`POST /api/auth/login` 新增必填 `loginType`（`user|enterprise`）；不匹配统一
   401 `invalid_credentials` 防枚举。`enterprise` 匹配 `personal|sub`，`user` 匹配 `kind='user'`。
   Web `/login` 默认「用户登录」Tab（用户名+密码，不显示邮箱验证码/忘记密码），可切「企业账号登录」
   （保留邮箱验证码登录与忘记密码）。CLI 管理员登录走企业账号（显式或默认 enterprise）。
2. **普通用户无邮箱**：open/invite 注册建 `kind='user'` 且不写 `account_emails`；邮箱验证码登录/
   找回密码/管理员加邮箱对 `kind=user` 拒绝（保持防枚举）；`/api/auth/me` 对 `kind=user` 返回
   `primaryEmail:null, emails:[]`；管理端 `/api/admin/accounts` 只列/只建企业账号；Magpie 绑定
   目标 `ListAccountsBrief` 仍包含普通用户。
3. **chat-web OIDC 接入**：迁移 0033 seed 公共客户端 `chat-web`（`kind=public`、PKCE 必填、
   redirect 精确匹配 chat.fde2e.com/alpha-chat/localhost:8090、scopes `openid profile`）。
   `/oauth/token`、`/.well-known/openid-configuration`（及 userinfo/revoke）对 `CHAT_CLIENT_ORIGINS`
   加 CORS + OPTIONS；`originGuard` 对 `/oauth/*` POST 放行 chat origins。新增匿名
   `POST /api/chat/auth/oidc/exchange`（Bearer OIDC access token → 校验 client=chat-web/未撤销/
   未过期/openid scope/账号 active 非 banned 非 mustChangePassword → 签发 chat_sessions Bearer
   30d，响应 `{token, account:{id,username,displayName}, expiresAt}`，审计 `chat.login.ok` meta 含
   `via:"oidc", clientId:"chat-web"`）。**删除 `POST /api/chat/auth/login`** 及对应测试/CLI 投影/
   publicAPIPaths 条目；保留 me/logout/config/key-ensure 的 chat Bearer 行为。
4. **WebAuthn / Passkeys**：新增 `webauthn_credentials`/`webauthn_ceremonies` 表（0033）与查询。
   新增公开登录端点 `POST /api/auth/webauthn/login/begin|finish`（支持 identifier 与 discoverable
   凭证；ceremony 一次性消费；signCount 回退拒绝；账号 active 校验；成功建立 Hive 会话与
   `login.webauthn.ok` 审计，失败防枚举统一文案）；新增需会话的凭据管理端点
   `GET /api/auth/webauthn/credentials`、`POST /api/auth/webauthn/register/begin|finish`、
   `POST .../credentials/{id}/rename`、`DELETE .../credentials/{id}`（命名/最后使用/备份状态/
   删除，凭据归属校验，写审计）。RP 配置默认启用并由 OIDC issuer 派生（`WEBAUTHN_RP_ID`/
   `WEBAUTHN_RP_ORIGINS` 可覆盖，开发支持 localhost；`WEBAUTHN_ENABLED=false` 才禁用并返回 503；
   env.example 补可选键）。Web `/account` 新增「通行密钥」管理卡
   （加载/空/错/不支持/成功五态）；`/login` 在支持时显示「使用通行密钥（Passkey）登录」，不支持时
   给出明确原因。
5. **OpenSpec / OpenAPI / CLI / 测试**：OpenAPI 重生成、browser-only CLI 例外条目、Go/Web 测试。

## Non-goals

- 不做可信设备管理（trusted_devices / 会话设备列表 / 设备指纹 / 重命名撤销），不做客户端识别和
  二维码/device code 登录方案；Passkey 凭据列表即「设备」管理面。
- 不做旧 chat 密码登录兼容层（alpha 阶段零兼容）；不保留 `/device` 页面。
- 不改 Magpie Key 业务（配置/余额/off-key 由 phase2-chat-runtime-config 覆盖）。
