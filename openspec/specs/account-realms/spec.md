# account-realms Specification

## Purpose
定义 Hive 统一账号内核的 realm（内部员工 / 外部客户）与主体类型（人类 / AI 员工）、统一登录中心与双入口 Host 分流、跨域会话与能力边界。

## Requirements

### Requirement: 账号 realm 与主体类型

账户 SHALL 具有 `realm ∈ {internal, external}` 与 `actor_kind ∈ {human, agent}`。`role=admin` MUST 仅属于 internal human；external 账号 MUST NOT 获得 admin 角色。`actor_kind` 是法律/社会身份标记：human 员工可记录社会身份与联系方式（可选、不强校验），agent（AI 员工）默认没有。旧 `kind`（personal/sub）与 `parent_id` 子账号模型 MUST 删除。

#### Scenario: 外部账号不可成为管理员

- **WHEN** 管理员尝试将 external 账号的角色设为 admin，或外部账号访问管理接口
- **THEN** 请求被拒（403/400），角色不变，记审计

#### Scenario: 内部 AI 员工

- **WHEN** 管理员在 internal realm 创建 actor_kind=agent 的员工账号
- **THEN** 账号落库 realm=internal、actor_kind=agent，可使用统一账密凭证与能力，且不要求人类社会身份字段

### Requirement: 统一登录中心与双入口 Host 分流

`account.fde2e.com` SHALL 是统一登录中心与用户端，所有人类账号（internal 与 external）均可在此登录并按 realm/能力使用消费级自助面（见用户端导航）；`hive.fde2e.com` SHALL 是内部管理端并保留自有登录页（Hive 管理端品牌 + 「使用 FDE2E 账户登录」入口跳 accounts），所有 internal 账号（human 与 agent，active、非强制改密）均可建立 hive 会话并按能力进入 hive 应用自助页（见 nav-capability）；管理端点（`/api/admin/*`）与员工/客户/企业/应用目录/权限模板/系统等管理组 MUST 仍仅 internal admin 可用。hive MUST 通过 accounts 登录建立会话，MUST NOT 采集密码/通行密钥或接受 external 账号；用户端 MUST NOT 暴露管理导航或管理 API。

#### Scenario: 统一登录不区分主体

- **WHEN** internal 员工与 external 客户分别打开 account.fde2e.com 登录页
- **THEN** 两者看到同一登录表单（用户名/密码 + Passkey + 同一标题「登录 FDE2E」）与同一找回入口，不出现主体类型/身份选择器或按 realm 切换的文案；登录后按 realm 与能力决定可见入口（external 不出现管理端入口）

#### Scenario: 外部客户访问管理端

- **WHEN** external 账号在 accounts 完成登录后尝试经 `redirectTo` 进入 hive.fde2e.com 管理端或调用管理 API
- **THEN** 不得换取 hive 管理会话（accounts 显示可读错误「当前账号不能进入 Hive 管理端」并留在 accounts）或 API 返回 403，不泄露管理数据

#### Scenario: 普通内部员工使用用户端自助

- **WHEN** 普通 internal 账号（非 admin）登录 account.fde2e.com
- **THEN** 用户端仍呈现消费级扁平导航，不出现管理导航；可经「Hive」应用进入 hive 自助页

#### Scenario: 普通内部员工使用 hive 自助

- **WHEN** 普通 internal 账号（非 admin）登录 account.fde2e.com 后经 `redirectTo` 进入 hive.fde2e.com 或经「Hive」应用打开
- **THEN** 可换取 hive 会话并进入 hive 管理端壳层，侧栏仅显示其能力门通过的应用自助条目（如 `tunnels:read` → 隧道），不显示员工管理/客户管理/企业管理/应用目录/权限模板/系统等管理组；访问 `/api/admin/*` 仍 403；accounts 用户端仍呈现消费级扁平一级导航

#### Scenario: URL 令牌登录入口与身份标识

- **WHEN** 用户打开 `hive.fde2e.com/mail?token=<AI 员工令牌>` 或 `account.fde2e.com?token=<AI 员工令牌>`
- **THEN** 两入口（`?token=` 常留地址栏，见 token-browser-login）以 URL 令牌身份访问对应 host 的受众（不建会话、不签 Cookie、不走 `/authorize`、不采集密码），进入目标页并显示「令牌登录」身份标识；external/human 令牌被拒并显示可读错误

### Requirement: Hive 登录跳转与 SSO 换取会话

hive.fde2e.com 未登录 MUST 渲染 Hive 登录页并提供「使用 FDE2E 账户登录」跳转 `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`；nginx MUST NOT 强制 302 到 accounts；hive 域 MUST NOT 采集密码/通行密钥。accounts 登录成功或已登录访问带 `redirectTo` 地址时 MUST 按白名单校验并签发一次性 `sso_code` 回跳 `<redirectTo>?sso_code=<code>`；hive MUST 以 `POST /api/auth/sso/exchange` 换取 host-only 管理会话；code MUST 单次、短时、绑定账号与 redirect；active 且非 mustChangePassword 的 internal 账号（human 与 agent）MUST 可换取；external/banned/mustChangePassword MUST NOT（401/403 并写审计）。

#### Scenario: Hive 登录跳转与一次性 code 换取会话

- **WHEN** 未登录 internal admin 访问 hive.fde2e.com 任一页面
- **THEN** nginx 不 302，hive SPA 渲染 Hive 登录页并展示「使用 FDE2E 账户登录」入口，点击后跳转 `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`；accounts 登录成功后按白名单 302 回 hive 并带 `?sso_code=<code>`；hive `POST /api/auth/sso/exchange` 换取 host-only 管理会话；重放同一 code 被拒（401/400）；hive 域 `/api/auth/login` 返回 404

#### Scenario: 已登录 accounts 带 redirectTo 自动回跳与非 admin 错误

- **WHEN** 已登录 accounts 的 internal admin 访问 `https://account.fde2e.com/login?redirectTo=<hive URL>` 或其它带 `redirectTo` 的 accounts 登录地址
- **THEN** accounts 不要求再次登录，直接按白名单校验并签发一次性 `sso_code` 回跳 `<redirectTo>?sso_code=<code>`；
  若当前账号为 external 账号，则显示可读错误「当前账号不能进入 Hive 管理端」并停留在 accounts，不签发 code、不建立 hive 会话

#### Scenario: redirectTo 白名单校验

- **WHEN** 登录链接的 `redirectTo` 指向非 hive 管理端 origin 或外部地址
- **THEN** accounts 拒绝回跳（不重定向到外部站点），登录仍在 accounts 域内完成

#### Scenario: 普通内部员工经 redirectTo 进入 hive 自助

- **WHEN** 普通 internal 账号（human 或 agent，非 admin，active，非 mustChangePassword）在 accounts 已登录并访问带 hive `redirectTo`（如 `/tunnels`）的地址
- **THEN** accounts 签发一次性 `sso_code` 回跳；hive `POST /api/auth/sso/exchange` 建立 audience=hive 会话并进入对应自助页；`/api/admin/*` 仍 403 并写审计

### Requirement: 跨域会话与受众隔离

两入口 SHALL 使用各自 host-only 会话 cookie，MUST NOT 在 `Domain=.fde2e.com` 下共享 cookie；会话记录 SHALL 带受众（`sessions.audience ∈ {accounts, hive}`）。accounts 专属用户 API 只接受 `accounts` 受众会话，hive 管理 API（`/api/admin/*`）只接受 `hive` 受众会话；同库复制会话 cookie 也不被接受。`GET /api/auth/me` SHALL 返回 `sessionAudience`（机器凭据为 `null`）；前端双入口守卫 MUST 将受众不匹配的浏览器会话视为未登录并跳对应入口登录页。internal 与 external 会话 MUST 按 realm 可区分并可在吊销时传播；外部账号 MUST NOT 获得 internal API 的会话。URL 令牌身份同样带请求 Host 决定的受众（`accounts` 或 `hive`），不落 sessions 表。

#### Scenario: cookie 不跨域

- **WHEN** 用户在 account.fde2e.com 登录后请求 hive.fde2e.com 的管理 API
- **THEN** accounts 会话 cookie 不被发送到 hive host；即使复制 accounts 会话 cookie 调 hive 管理 API 也因 `audience='accounts'` 被拒（401/403）；accounts 专属用户 API（`/api/me/*`、`/api/mail/me*`、`/api/chat/*`、`/api/oauth/consent/*`、`/api/cli/*`、`/api/auth/*` 自助面）同样拒绝 hive 受众会话

#### Scenario: 封禁传播

- **WHEN** 管理员封禁一个 external 账号
- **THEN** 该账号在 accounts 域与所有应用（含 OIDC/chat/token-api）的会话与令牌失效，无法继续访问

#### Scenario: 过期受众会话不再渲染控制台

- **WHEN** 浏览器在 hive.fde2e.com 持有 audience=accounts 的 hive_session Cookie 并访问 hive 控制台任意页面
- **THEN** `GET /api/auth/me` 返回 200 且 `sessionAudience="accounts"`（受众不匹配仍 200 供前端判定）；SPA 守卫视其为未登录并跳 `/login?redirectTo=<当前 hive URL>`（展示「使用 FDE2E 账户登录」，经 accounts 登录与授权确认换取 hive 受众会话），不渲染管理页面、不出现「管理接口只接受 hive 管理端会话」的满屏错误

#### Scenario: 入口与受众匹配正常进入

- **WHEN** 浏览器在 hive.fde2e.com 持 audience=hive 会话
- **THEN** `sessionAudience="hive"`，守卫放行；在 account.fde2e.com 持 audience=accounts 会话则 `sessionAudience="accounts"`，用户端守卫放行；accounts 入口遇 hive 受众会话视为未登录跳 `/login`

#### Scenario: 机器凭据 sessionAudience 为 null

- **WHEN** 请求 `/api/auth/me` 以 API 令牌（Bearer）认证
- **THEN** 响应含 `sessionAudience: null`，不参与浏览器入口受众判定

#### Scenario: accounts 多账户挂载 Cookie 不跨域

- **WHEN** 用户在 account.fde2e.com 挂载了多个账户
- **THEN** 多账户会话列表只存于 accounts host-only Cookie（`hive_accounts`，HttpOnly/SameSite=Lax/Secure）且只被 accounts 域读取；hive.fde2e.com 不接收该 Cookie，hive 始终只有单一 host-only 会话（由所选账户的 sso_code 换取）

#### Scenario: hive 会话查看工作邮箱设置

- **WHEN** 已登录 hive.fde2e.com 的 internal 账号（或 URL 令牌身份的 AI 员工）请求 `GET /api/mail/me`
- **THEN** 接受 hive 受众会话/身份并返回自己的邮箱信息；无 `mail.basic` 能力或无邮箱返回 403/404；external 账号仍被拒

#### Scenario: URL 令牌身份受众不串与吊销传播

- **WHEN** 在 account 域以 URL 令牌访问后改在 hive 域携带同一令牌访问 `/api/me/*`，或令牌被吊销/轮换/过期后继续使用
- **THEN** 前者因受众由请求 Host 决定（hive 受众）被 403；后者下一次请求 401 `E_INVALID_CREDENTIALS`，不依赖任何会话行；URL 令牌身份按令牌当前有效性与作用域逐请求强制

#### Scenario: 双受众工作邮箱接口

- **WHEN** 浏览器持 accounts 或 hive 受众会话，或 URL 令牌身份，请求 `/api/mail/me*`
- **THEN** `/api/mail/me*` 为双受众（accounts 或 hive 会话均可），仍按 `mail.basic` 能力与令牌作用域强制

### Requirement: 双受众资源 API 端点强制

资源治理/管理面 API（tunnels/webrtc/domains/tokens/audit/models/apps/token-api/dive/mail 管理/contact 管理/`GET /api/oauth/consents`）SHALL 为双受众（`accounts` 与 `hive` 会话均可），但 MUST 逐端点强制 realm、capability、应用状态/授权与 console-only 的 internal admin + `issued_via=cli`；`/api/models/ws`、`/api/token-api/ws` 等独立 WS 在握手内执行同一规则。

#### Scenario: 双受众端点强制

- **WHEN** accounts 受众会话调用 `/api/models/ws` 或任一资源治理端点
- **THEN** 握手/端点按 realm、capability 与应用状态逐项校验，console-only 端点仅接受 internal admin 且 `issued_via=cli` 的会话

### Requirement: 能力可授予范围

能力定义 SHALL 声明可授予 realm 范围（internal / external / both）。向 external 账号授予 internal-only 能力 MUST 被拒绝；所有管理 API 与资源 API SHALL 按 realm 与能力强制，不得只依赖前端隐藏。能力授权可附带 `domain_scope` 域名范围（见 domain-management）；范围不改变 realm 可授予性。迁移 0049 将 `domains:*` 的 `realm_scope` 回填为 internal 并清理 external 存量授权。

#### Scenario: 越界能力授予被拒

- **WHEN** 管理员向 external 账号授予 `accounts:write` 等 internal-only 能力
- **THEN** 返回 400 或 403，不写入 capability_grants，记审计失败

#### Scenario: 外部资源接口强制拒绝

- **WHEN** external 账号直接调用仅限内部资源的接口（如管理面、邮件与内部接入接口）
- **THEN** 后端按 realm/能力返回 403，不因前端未显示入口而放行

#### Scenario: 域名范围不改变 realm 规则

- **WHEN** 向 external 账号授予带 `domain_scope` 的 `domains:*` 能力（internal-only 能力）
- **THEN** 仍按 realm 可授予性被拒绝（400/403），`domain_scope` 不使能力跨 realm 可授予

### Requirement: 旧登录域 302 重定向

`accounts.fde2e.com` SHALL 对所有路径（含 `/api/*`、`/.well-known/*`、`/oauth/*`、`/cli/authorize` 与页面）返回 `302` 到 `https://account.fde2e.com<同路径与查询串>`；MUST NOT 代理 API、MUST NOT 签发或读取会话 Cookie、MUST NOT 暴露 OIDC/CLI 端点；新域 `account.fde2e.com` 的 `/api/admin/*` 仍 404。

#### Scenario: 旧域路径与查询串 302 保留

- **WHEN** 请求 `https://accounts.fde2e.com/` 或 `https://accounts.fde2e.com/login?redirectTo=%2Fapps`
- **THEN** 返回 302 到 `https://account.fde2e.com/` 或 `https://account.fde2e.com/login?redirectTo=%2Fapps`（path+query 原样保留），响应无 Set-Cookie、不代理到 API

#### Scenario: 旧域不服务登录/API/OIDC 端点

- **WHEN** 请求 `https://accounts.fde2e.com/api/auth/login`、`https://accounts.fde2e.com/.well-known/openid-configuration` 或 `https://accounts.fde2e.com/oauth/token`
- **THEN** 同样返回 302 到对应 `https://account.fde2e.com<path>`（不服务该端点）；同时新域 `https://account.fde2e.com/api/auth/login`、`/.well-known/openid-configuration`、`/oauth/token` 由 API 正常处理

### Requirement: 工作邮箱自助接口双受众

`GET /api/mail/me` 与 `POST /api/mail/me/password` SHALL 为双受众（`accounts` 与 `hive` 受众会话均可）：accounts 用户端与 hive 管理端的工作邮箱页面共用这两个自助端点，hive 受众会话不得因受众门得到 403。两接口 MUST 保持原有 realm 与能力门（`mail.basic` 且 internal，external 即使有遗留 `mail.basic` 也 403 并写 `realm_external` 失败审计）；密码重置 MUST 仅浏览器会话可用（机器凭据 403）并校验当前 FDE2E 密码；机器凭据访问 `GET /api/mail/me` MUST 显式携带 `mail:read` scope。`/api/mail/webmail/*` 同样保持双受众。

#### Scenario: hive 会话读写自己的工作邮箱

- **WHEN** 持 `mail.basic` 的 internal 账号以 hive 受众会话请求 `GET /api/mail/me` 或 `POST /api/mail/me/password`
- **THEN** 不再被受众门拦下（200/401 按密码校验），返回本人邮箱与一次性密码；无 `mail.basic` 的 internal 或 external 仍 403；accounts 受众会话行为不变

#### Scenario: 机器凭据保持邮件 scope 规则

- **WHEN** 机器凭据以 `mail:read` scope 请求 `GET /api/mail/me`，或不带 `mail:read`，或尝试重置密码
- **THEN** 带 `mail:read` 放行；缺 scope 403；重置密码因需校验当前 FDE2E 密码一律 403（仅浏览器）
