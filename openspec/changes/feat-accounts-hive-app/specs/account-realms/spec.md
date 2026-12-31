# account-realms Specification (delta: feat-accounts-hive-app)

## MODIFIED Requirements

### Requirement: 统一登录中心与双入口 Host 分流

`account.fde2e.com` SHALL 是统一登录中心与用户端，所有人类账号（internal 与 external）均可在此登录并按 realm/能力使用消费级自助面（首页、我的应用、账号信息、登录与安全、关联的应用、我的组织）；`hive.fde2e.com` SHALL 是内部管理端并保留自有登录页（Hive 管理端品牌 + 「使用 FDE2E 账户登录」入口跳 accounts），所有 internal human 账号（active、非强制改密）均可建立 hive 会话并按能力进入 hive 的应用自助页（交易/隧道/WebRTC/域名/工作邮箱等，见 nav-capability）；管理端点（`/api/admin/*`）与员工管理/客户管理/企业管理/应用目录/权限模板/系统等管理组 MUST 仍仅 internal admin 可用。hive MUST 通过 accounts 登录建立会话，MUST NOT 采集密码/通行密钥或接受 external 账号；用户端 MUST NOT 暴露管理导航或管理 API。

#### Scenario: 统一登录不区分主体

- **WHEN** internal 员工与 external 客户分别打开 account.fde2e.com 登录页
- **THEN** 两者看到同一登录表单（用户名/密码 + Passkey + 同一标题「登录 FDE2E」）与同一找回入口，不出现主体类型/身份选择器或按 realm 切换的文案；登录后按 realm 与能力决定可见入口（external 不出现管理端入口）

#### Scenario: 外部客户访问管理端

- **WHEN** external 账号在 accounts 完成登录后尝试经 `redirectTo` 进入 hive.fde2e.com 或调用管理 API
- **THEN** 不得换取 hive 管理会话（accounts 显示可读错误「当前账号不能进入 Hive 管理端」并留在 accounts）或 API 返回 403，不泄露管理数据

#### Scenario: 普通内部员工使用用户端自助

- **WHEN** 普通 internal 员工（非 admin）登录 account.fde2e.com
- **THEN** 用户端仍呈现消费级扁平导航，不出现管理导航；可经「Hive」应用进入 hive 自助页

#### Scenario: 普通内部员工使用 hive 自助

- **WHEN** 普通 internal 员工（非 admin）登录 account.fde2e.com 后经 `redirectTo` 进入 hive.fde2e.com 或经「Hive」应用打开
- **THEN** 可换取 hive 会话并进入 hive 管理端壳层，侧栏仅显示其能力门通过的应用自助条目（如 `tunnels:read` → 隧道），不显示员工管理/客户管理/企业管理/应用目录/权限模板/系统等管理组；访问 `/api/admin/*` 仍 403；accounts 用户端仍呈现消费级扁平一级导航

### Requirement: Hive 登录跳转与 SSO 换取会话

hive.fde2e.com 未登录 MUST 渲染 Hive 登录页（Hive 管理端品牌）并提供「使用 FDE2E 账户登录」跳转 `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`；nginx MUST NOT 对 hive 页面请求强制 302 到 accounts；hive 域 MUST NOT 采集密码/通行密钥，`/api/auth/login` 等仍 404。accounts 登录成功或已登录访问带 `redirectTo` 地址时 MUST 按白名单校验并签发一次性 `sso_code` 回跳 `<redirectTo>?sso_code=<code>`；hive MUST 以 `POST /api/auth/sso/exchange` 换取 host-only 管理会话；code MUST 单次、短时、绑定账号与 redirect；MUST 允许 internal human active 且非 mustChangePassword 的任意账号换取 hive 会话（admin 与普通员工均可），external、agent、banned 或 mustChangePassword 账号 MUST NOT 换取（401/403 并写审计）。

#### Scenario: Hive 登录跳转与一次性 code 换取会话

- **WHEN** 未登录 internal admin 访问 hive.fde2e.com 任一页面
- **THEN** nginx 不 302，hive SPA 渲染 Hive 登录页并展示「使用 FDE2E 账户登录」入口，点击后跳转 `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`；accounts 登录成功后按白名单 302 回 hive 并带 `?sso_code=<code>`；hive `POST /api/auth/sso/exchange` 换取 host-only 管理会话；重放同一 code 被拒（401/400）；hive 域 `/api/auth/login` 返回 404

#### Scenario: 已登录 accounts 带 redirectTo 自动回跳与非 admin 错误

- **WHEN** 已登录 accounts 的 internal admin 访问 `https://account.fde2e.com/login?redirectTo=<hive URL>` 或其它带 `redirectTo` 的 accounts 登录地址
- **THEN** accounts 不要求再次登录，直接按白名单校验并签发一次性 `sso_code` 回跳 `<redirectTo>?sso_code=<code>`；
  若当前账号为 external（或非 internal human），则显示可读错误「当前账号不能进入 Hive 管理端」并停留在 accounts，不签发 code、不建立 hive 会话

#### Scenario: redirectTo 白名单校验

- **WHEN** 登录链接的 `redirectTo` 指向非 hive 管理端 origin 或外部地址
- **THEN** accounts 拒绝回跳（不重定向到外部站点），登录仍在 accounts 域内完成

#### Scenario: 普通内部员工经 redirectTo 进入 hive 自助

- **WHEN** 普通 internal human（非 admin，active，非 mustChangePassword）在 accounts 已登录并访问带 hive `redirectTo`（如 `/tunnels`）的地址
- **THEN** accounts 签发一次性 `sso_code` 回跳；hive `POST /api/auth/sso/exchange` 建立 audience=hive 会话并进入对应自助页；`/api/admin/*` 仍 403 并写审计

