# account-realms Specification (delta: feat-agent-attachment-token-login)

## MODIFIED Requirements

### Requirement: 统一登录中心与双入口 Host 分流

`account.fde2e.com` SHALL 是统一登录中心与用户端，所有人类账号（internal 与 external）均可在此登录并按 realm/能力使用消费级自助面（首页、我的应用、账号信息、登录与安全、关联的应用、我的组织）；`hive.fde2e.com` SHALL 是内部管理端并保留自有登录页（Hive 管理端品牌 + 「使用 FDE2E 账户登录」入口跳 accounts），所有 internal 账号（human 与 agent）可建立 hive 会话，管理端点（`/api/admin/*`）仅 internal admin 可用。hive MUST 通过 accounts 登录建立会话，MUST NOT 采集密码/通行密钥或接受 external 账号；用户端 MUST NOT 暴露管理导航或管理 API。两入口 MUST 另提供令牌快速登录入口（`?token=`，见 token-browser-login），仅接受 AI 员工 API 令牌。

#### Scenario: 统一登录不区分主体

- **WHEN** internal 员工与 external 客户分别打开 account.fde2e.com 登录页
- **THEN** 两者看到同一登录表单（用户名/密码 + Passkey + 同一标题「登录 FDE2E」）与同一找回入口，不出现主体类型/身份选择器或按 realm 切换的文案；登录后按 realm 与能力决定可见入口（external 不出现管理端入口）

#### Scenario: 外部客户访问管理端

- **WHEN** external 账号在 accounts 完成登录后尝试经 `redirectTo` 进入 hive.fde2e.com 管理端或调用管理 API
- **THEN** 不得换取 hive 管理会话（accounts 显示可读错误并留在 accounts）或 API 返回 403，不泄露管理数据

#### Scenario: 普通内部员工使用用户端自助

- **WHEN** 普通 internal 员工（非 admin）登录 account.fde2e.com
- **THEN** 用户端仅呈现消费级扁平一级导航（首页/我的应用/账号信息/登录与安全/关联的应用/我的组织）与按其能力开放的应用卡片/登录与安全卡片，不出现管理导航；访问 hive.fde2e.com 管理端或 `/api/admin/*` 被拒

#### Scenario: 令牌快速登录入口与身份标识

- **WHEN** 用户打开 `hive.fde2e.com/mail?token=<AI 员工令牌>` 或 `account.fde2e.com?token=<AI 员工令牌>`
- **THEN** 由令牌兑换建立对应 host-only 受众会话（不走 `/authorize`、不采集密码），进入目标页并显示「令牌登录」身份标识；external/human 令牌被拒并显示可读错误

### Requirement: 跨域会话与受众隔离

两入口 SHALL 使用各自 host-only 会话 cookie，MUST NOT 在 `Domain=.fde2e.com` 下共享 cookie；会话记录 SHALL 带受众（`sessions.audience ∈ {accounts, hive}`）。accounts 专属用户 API（`/api/me/*`、`/api/chat/*`、`/api/oauth/consent/*`、`/api/cli/*`、`/api/auth/*` 自助面）只接受 `accounts` 受众会话，hive 管理 API（`/api/admin/*`）只接受 `hive` 受众会话；同库复制会话 cookie 也不被接受。`/api/mail/me*` SHALL 为双受众（accounts 或 hive 会话均可，仍按 `mail.basic` 能力与令牌作用域强制）；令牌快速登录会话 SHALL 按令牌 `origin_token_id` 的当前有效性与作用域逐请求强制。internal 与 external 会话 MUST 按 realm 可区分并可在吊销时传播；外部账号 MUST NOT 获得 internal API 的会话。

#### Scenario: cookie 不跨域

- **WHEN** 用户在 account.fde2e.com 登录后请求 hive.fde2e.com 的管理 API
- **THEN** accounts 会话 cookie 不被发送到 hive host；即使复制 accounts 会话 cookie 调 hive 管理 API 也因 `audience='accounts'` 被拒（401/403）

#### Scenario: 封禁传播

- **WHEN** 管理员封禁一个 external 账号
- **THEN** 该账号在 accounts 域与所有应用（含 OIDC/chat/token-api）的会话与令牌失效，无法继续访问

#### Scenario: hive 会话查看工作邮箱设置

- **WHEN** 已登录 hive.fde2e.com 的 internal 账号（或令牌登录的 AI 员工）请求 `GET /api/mail/me`
- **THEN** 接受 hive 受众会话并返回自己的邮箱信息；无 `mail.basic` 能力或无邮箱返回 403/404；external 账号仍被拒

#### Scenario: 令牌会话受众不串与吊销传播

- **WHEN** 以令牌兑换建立的 hive 会话复制 cookie 调 `/api/me/*`，或令牌被吊销后继续使用该会话
- **THEN** 前者因受众不符 403；后者 401 且令牌会话无法访问任何受保护 API
