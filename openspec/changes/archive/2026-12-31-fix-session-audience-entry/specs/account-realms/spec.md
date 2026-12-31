# account-realms — delta

## MODIFIED Requirements

### Requirement: 跨域会话与受众隔离

两入口 SHALL 使用各自 host-only 会话 cookie，MUST NOT 在 `Domain=.fde2e.com` 下共享 cookie；会话记录 SHALL 带受众（`sessions.audience ∈ {accounts, hive}`）。accounts 专属用户 API（`/api/me/*`、`/api/mail/me*`、`/api/chat/*`、`/api/oauth/consent/*`、`/api/cli/*`、`/api/auth/*` 自助面）只接受 `accounts` 受众会话，hive 管理 API（`/api/admin/*`）只接受 `hive` 受众会话；同库复制会话 cookie 也不被接受。internal 与 external 会话 MUST 按 realm 可区分并可在吊销时传播；外部账号 MUST NOT 获得 internal API 的会话。`GET /api/auth/me` SHALL 返回 `sessionAudience`（`accounts` | `hive`；机器凭据为 `null`），受众不匹配时仍返回 200 供前端判定；前端双入口守卫（hive 入口要求 `hive`、accounts 入口要求 `accounts`）MUST 将受众不匹配的浏览器会话视为未登录并跳转对应入口登录页（hive 入口 `/login?redirectTo=<当前 hive URL>` 经 accounts 登录与授权确认换取 hive 受众会话），MUST NOT 渲染控制台或满屏错误。

#### Scenario: cookie 不跨域

- **WHEN** 用户在 account.fde2e.com 登录后请求 hive.fde2e.com 的管理 API
- **THEN** accounts 会话 cookie 不被发送到 hive host；即使复制 accounts 会话 cookie 调 hive 管理 API 也因 `audience='accounts'` 被拒（401/403）

#### Scenario: 封禁传播

- **WHEN** 管理员封禁一个 external 账号
- **THEN** 该账号在 accounts 域与所有应用（含 OIDC/chat/token-api）的会话与令牌失效，无法继续访问

#### Scenario: 过期受众会话不再渲染控制台

- **WHEN** 浏览器在 hive.fde2e.com 持有 audience=accounts 的 hive_session Cookie 并访问 hive 控制台任意页面
- **THEN** `GET /api/auth/me` 返回 200 且 `sessionAudience="accounts"`；SPA 守卫视其为未登录并跳 `/login?redirectTo=<当前 hive URL>`（展示「使用 FDE2E 账户登录」），不渲染管理页面、不出现「管理接口只接受 hive 管理端会话」的满屏错误

#### Scenario: 入口与受众匹配正常进入

- **WHEN** 浏览器在 hive.fde2e.com 持 audience=hive 会话
- **THEN** `sessionAudience="hive"`，守卫放行；在 account.fde2e.com 持 audience=accounts 会话则 `sessionAudience="accounts"`，用户端守卫放行；accounts 入口遇 hive 受众会话视为未登录跳 `/login`

#### Scenario: 机器凭据 sessionAudience 为 null

- **WHEN** 请求 `/api/auth/me` 以 API 令牌（Bearer）认证
- **THEN** 响应含 `sessionAudience: null`，不参与浏览器入口受众判定
