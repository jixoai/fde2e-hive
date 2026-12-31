# account-realms Specification (delta: feat-accounts-multi-session-consent)

## MODIFIED Requirements

### Requirement: 统一登录中心与双入口 Host 分流

`account.fde2e.com` SHALL 是统一登录中心与用户端，所有人类账号（internal 与 external）均可在此登录并按 realm/能力使用消费级自助面（首页、我的应用、账号信息、登录与安全、关联的应用、我的组织）；`hive.fde2e.com` SHALL 是内部管理端并保留自有登录页（Hive 管理端品牌 + 「使用 FDE2E 账户登录」入口跳 accounts 授权流程），所有 internal 账号（human 与 agent，active 非强制改密）可建立 hive 会话（见「Hive 登录跳转与 SSO 换取会话」），管理端点（`/api/admin/*`）仅 internal admin 可用。accounts 域 MUST 支持同时挂载多个 FDE2E 账户（Google 式多账号会话：多个 accounts 会话并存于 `hive_accounts` Cookie，`hive_session` 指向当前活跃账户），登录 FDE2E 应用（hive）时 MUST 经过账户选择与授权确认步骤（可切换不同账户，见 account-sessions）。hive MUST 通过 accounts 登录建立会话，MUST NOT 采集密码/通行密钥或接受 external 账号；用户端 MUST NOT 暴露管理导航或管理 API。

#### Scenario: 统一登录不区分主体

- **WHEN** internal 员工与 external 客户分别打开 account.fde2e.com 登录页
- **THEN** 两者看到同一登录表单（用户名/密码 + Passkey + 同一标题「登录 FDE2E」）与同一找回入口，不出现主体类型/身份选择器或按 realm 切换的文案；登录后按 realm 与能力决定可见入口（external 不出现管理端入口）

#### Scenario: 外部客户访问管理端

- **WHEN** external 账号在 accounts 完成登录后尝试经 `redirectTo` 进入 hive.fde2e.com 管理端或调用管理 API
- **THEN** 不得换取 hive 管理会话（accounts 显示可读错误并留在 accounts）或 API 返回 403，不泄露管理数据

#### Scenario: 普通内部员工使用用户端自助

- **WHEN** 普通 internal 员工（非 admin）登录 account.fde2e.com
- **THEN** 用户端仅呈现消费级扁平一级导航（首页/我的应用/账号信息/登录与安全/关联的应用/我的组织）与按其能力开放的应用卡片/登录与安全卡片，不出现管理导航；访问 hive.fde2e.com 管理端或 `/api/admin/*` 被拒

### Requirement: Hive 登录跳转与 SSO 换取会话

hive.fde2e.com 未登录 MUST 渲染 Hive 登录页（Hive 管理端品牌）并提供「使用 FDE2E 账户登录」跳转 `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`；nginx MUST NOT 对 hive 页面请求强制 302 到 accounts；hive 域 MUST NOT 采集密码/通行密钥，`/api/auth/login` 等仍 404。accounts 访问带 `redirectTo` 地址时 MUST 进入账户选择 + 授权确认流程（不得自动签发 `sso_code` 直接跳转）：已挂载账户存在时先展示账户选择（可「使用其他账号登录」），选定或登录账户后展示授权确认页（所选账户、请求项、切换账号、取消/允许），用户显式点击「允许」后服务端 MUST 经 `POST /api/auth/sso/consent` 按白名单校验并签发一次性 `sso_code` 回跳 `<redirectTo>?sso_code=<code>`；点击「取消」MUST NOT 签发 code（写拒绝审计并回 hive 登录页提示「已取消授权」）。hive MUST 以 `POST /api/auth/sso/exchange` 换取 host-only 管理会话；code MUST 单次、短时、绑定账号与 redirect，仅 internal（human 与 agent）active 且非 mustChangePassword 可换取；external、banned、mustChangePassword 一律拒绝并审计。

#### Scenario: Hive 登录跳转与一次性 code 换取会话

- **WHEN** 未登录 internal admin 访问 hive.fde2e.com 任一页面
- **THEN** nginx 不 302，hive SPA 渲染 Hive 登录页并展示「使用 FDE2E 账户登录」入口，点击后跳转 `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`；accounts 登录成功（或选已挂载账户）后进入授权确认页，用户点「允许」后按白名单签发一次性 `sso_code` 并回跳 hive 带 `?sso_code=<code>`；hive `POST /api/auth/sso/exchange` 换取 host-only 管理会话；重放同一 code 被拒（401/400）；hive 域 `/api/auth/login` 返回 404

#### Scenario: 已登录 accounts 带 redirectTo 自动回跳与非 admin 错误

- **WHEN** 已登录 accounts 的 internal 账号访问 `https://account.fde2e.com/login?redirectTo=<hive URL>` 或其它带 `redirectTo` 的 accounts 登录地址
- **THEN** accounts 不自动签发 `sso_code`、不自动跳转；展示账户选择（已挂载多个账户时）与授权确认页；仅点击「允许」后按白名单签发 `sso_code` 并回跳；
  若当前账号为 external，则显示可读错误「当前账号不能进入 Hive 管理端」并停留在 accounts，不签发 code、不建立 hive 会话

#### Scenario: redirectTo 白名单校验

- **WHEN** 登录链接的 `redirectTo` 指向非 hive 管理端 origin 或外部地址
- **THEN** accounts 拒绝回跳（不重定向到外部站点），登录仍在 accounts 域内完成

#### Scenario: 已登录带 redirectTo 不自动跳转，必须经授权确认

- **WHEN** 已登录 accounts 的 internal 账号访问 `https://account.fde2e.com/login?redirectTo=<hive URL>` 或 `/` 带 `redirectTo`
- **THEN** 不自动签发 `sso_code`、不跳转；展示账户选择（若有多个挂载账户）与授权确认页（显示所选账户与权限项，可「切换账号」）；仅点击「允许」后签发 `sso_code` 并回跳 hive

#### Scenario: 授权步骤可切换不同已挂载账户

- **WHEN** browser 已挂载账户 A 与账户 B，用户为 hive 授权选择账户 B
- **THEN** 授权确认页显示 B，签发绑定 B 的 `sso_code`，hive 换取的是 B 的 hive 会话；选「切换账号」可返回账户选择改选 A 或「使用其他账号登录」

### Requirement: 跨域会话与受众隔离

两入口 SHALL 使用各自 host-only 会话 cookie，MUST NOT 在 `Domain=.fde2e.com` 下共享 cookie；会话记录 SHALL 带受众（`sessions.audience ∈ {accounts, hive}`）。accounts 专属用户 API（`/api/me/*`、`/api/mail/me*`、`/api/chat/*`、`/api/oauth/consent/*`、`/api/cli/*`、`/api/auth/*` 自助面）只接受 `accounts` 受众会话，hive 管理 API（`/api/admin/*`）只接受 `hive` 受众会话；同库复制会话 cookie 也不被接受。internal 与 external 会话 MUST 按 realm 可区分并可在吊销时传播；外部账号 MUST NOT 获得 internal API 的会话。

#### Scenario: cookie 不跨域

- **WHEN** 用户在 account.fde2e.com 登录后请求 hive.fde2e.com 的管理 API
- **THEN** accounts 会话 cookie 不被发送到 hive host；即使复制 accounts 会话 cookie 调 hive 管理 API 也因 `audience='accounts'` 被拒（401/403）

#### Scenario: 封禁传播

- **WHEN** 管理员封禁一个 external 账号
- **THEN** 该账号在 accounts 域与所有应用（含 OIDC/chat/token-api）的会话与令牌失效，无法继续访问

#### Scenario: accounts 多账户挂载 Cookie 不跨域

- **WHEN** 用户在 account.fde2e.com 挂载了多个账户
- **THEN** 多账户会话列表只存于 accounts host-only Cookie（`hive_accounts`，HttpOnly/SameSite=Lax/Secure）且只被 accounts 域读取；hive.fde2e.com 不接收该 Cookie，hive 始终只有单一 host-only 会话（由所选账户的 sso_code 换取）


## ADDED Requirements

### Requirement: accounts 授权页面文案与取消

accounts 授权确认页 MUST 使用消费级白话（不出现 realm/actor_kind/能力 slug/授权范围等内部术语）：标题如「授权 Hive 使用你的 FDE2E 账号」、权限项说明共享内容（名字与用户名、以所选账号登录 Hive 管理端）、按钮「允许」/「取消」/「切换账号」/「使用其他账号登录」；取消后返回 hive 登录页并显示「已取消授权，未授予访问」。hive 登录页收到 `?auth=denied` MUST 显示该提示且不进入自动重试。

#### Scenario: 取消授权

- **WHEN** 用户在授权确认页点击「取消」
- **THEN** 不签发 `sso_code`；写 `sso.consent.deny` 审计；hive 登录页显示「已取消授权」提示并可重新发起
