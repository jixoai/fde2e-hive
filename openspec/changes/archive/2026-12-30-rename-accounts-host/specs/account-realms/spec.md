# account-realms Specification (delta: rename-accounts-host)

## MODIFIED Requirements

### Requirement: 统一登录中心与双入口 Host 分流

`account.fde2e.com` SHALL 是统一登录中心与用户端，所有人类账号（internal 与 external）均可
在此登录并按 realm/能力使用自助面（首页、我的应用、账号信息、登录与安全、关联的应用、我的组织、原控制台非管理面资源）；
`hive.fde2e.com` SHALL 是内部管理端，仅 internal admin 可建立管理会话，管理端点
（`/api/admin/*`）仅 internal admin 可用。hive MUST 通过 accounts 登录建立会话，MUST NOT
接受密码直输或 external/非 admin 账号；用户端 MUST NOT 暴露管理导航或管理 API。

#### Scenario: 统一登录不区分主体

- **WHEN** internal 员工与 external 客户分别打开 account.fde2e.com 登录页
- **THEN** 两者看到同一登录表单（用户名/密码 + Passkey + 同一标题「登录 FDE2E」）与同一找回入口，不出现主体类型/身份选择器或按 realm 切换的文案；登录后按 realm 与能力决定可见入口（external 不出现管理端入口）

#### Scenario: 外部客户访问管理端

- **WHEN** external 账号尝试在 hive.fde2e.com 登录或调用管理 API
- **THEN** 登录被拒或 API 返回 403，不建立管理会话，不泄露管理数据

#### Scenario: 普通内部员工使用用户端自助

- **WHEN** 普通 internal 员工在 account.fde2e.com 访问隧道/域名/WebRTC 等自助页面
- **THEN** 按既有能力授权可见可操作；访问 hive.fde2e.com 管理端或 `/api/admin/*` 被拒

### Requirement: Hive 登录跳转与 SSO 换取会话

hive.fde2e.com 未登录访问 MUST 302 到 `https://account.fde2e.com/?redirectTo=<当前 hive URL
编码>`；accounts 完成登录后 MUST 按白名单校验 `redirectTo`（仅 hive origin/管理端路径，外部
地址拒绝回跳），校验通过后 302 回 hive 并携带一次性 code。hive MUST 以
`POST /api/auth/sso/exchange` 换取 host-only 管理会话；code MUST 单次、短时有效、绑定账号与
redirect，重放或过期 MUST 拒绝；非 internal 或非 admin 账号不得换得管理会话。

#### Scenario: Hive 登录跳转与一次性 code 换取会话

- **WHEN** 未登录 internal admin 访问 hive.fde2e.com
- **THEN** 302 到 `account.fde2e.com/?redirectTo=...`；accounts 登录成功后按白名单 302 回 hive 并带一次性 code；
  hive `POST /api/auth/sso/exchange` 换取 host-only 管理会话；重放同一 code 被拒（401/400）；
  非 internal 或非 admin 账号完成登录也不得换得管理会话

#### Scenario: redirectTo 白名单校验

- **WHEN** 登录链接的 `redirectTo` 指向非 hive 管理端 origin 或外部地址
- **THEN** accounts 拒绝回跳（不重定向到外部站点），登录仍在 accounts 域内完成

### Requirement: 跨域会话与受众隔离

两入口 SHALL 使用各自 host-only 会话 cookie，MUST NOT 在 `Domain=.fde2e.com` 下共享 cookie；会话记录 SHALL 带受众（`sessions.audience ∈ {accounts, hive}`）。accounts 专属用户 API（`/api/me/*`、`/api/mail/me*`、`/api/chat/*`、`/api/oauth/consent/*`、`/api/cli/*`、`/api/auth/*` 自助面）只接受 `accounts` 受众会话，hive 管理 API（`/api/admin/*`）只接受 `hive` 受众会话；同库复制会话 cookie 也不被接受。internal 与 external 会话 MUST 按 realm 可区分并可在吊销时传播；外部账号 MUST NOT 获得 internal API 的会话。

#### Scenario: cookie 不跨域

- **WHEN** 用户在 account.fde2e.com 登录后请求 hive.fde2e.com 的管理 API
- **THEN** accounts 会话 cookie 不被发送到 hive host；即使复制 accounts 会话 cookie 调 hive 管理 API 也因 `audience='accounts'` 被拒（401/403）

#### Scenario: 封禁传播

- **WHEN** 管理员封禁一个 external 账号
- **THEN** 该账号在 accounts 域与所有应用（含 OIDC/chat/token-api）的会话与令牌失效，无法继续访问

## ADDED Requirements

### Requirement: 旧登录域 302 重定向

`accounts.fde2e.com` SHALL 对所有路径（含 `/api/*`、`/.well-known/*`、`/oauth/*`、`/cli/authorize` 与页面）返回 `302` 到 `https://account.fde2e.com<同路径与查询串>`；MUST NOT 代理 API、MUST NOT 签发或读取会话 Cookie、MUST NOT 暴露 OIDC/CLI 端点；新域 `account.fde2e.com` 的 `/api/admin/*` 仍 404。

#### Scenario: 旧域路径与查询串 302 保留

- **WHEN** 请求 `https://accounts.fde2e.com/` 或 `https://accounts.fde2e.com/login?redirectTo=%2Fapps`
- **THEN** 返回 302 到 `https://account.fde2e.com/` 或 `https://account.fde2e.com/login?redirectTo=%2Fapps`（path+query 原样保留），响应无 Set-Cookie、不代理到 API

#### Scenario: 旧域不服务登录/API/OIDC 端点

- **WHEN** 请求 `https://accounts.fde2e.com/api/auth/login`、`https://accounts.fde2e.com/.well-known/openid-configuration` 或 `https://accounts.fde2e.com/oauth/token`
- **THEN** 同样返回 302 到对应 `https://account.fde2e.com<path>`（不服务该端点）；同时新域 `https://account.fde2e.com/api/auth/login`、`/.well-known/openid-configuration`、`/oauth/token` 由 API 正常处理
