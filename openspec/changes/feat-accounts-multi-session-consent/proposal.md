# Proposal: feat-accounts-multi-session-consent —— accounts 多账户挂载/切换 + FDE2E 应用登录的刚性授权确认流程

## Why

Owner 2026-12-31 两条新要求：

1. 「hive 在使用 fde2e 账户登录的时候，应该要有一个授权过程才对，现在是直接什么动作都没有直接跳转了。
   这个授权步骤是刚性确认的，因为用户可能需要登录其它账户。」
2. 「我们需要支持同时登录多个 fde2e 账户（account 支持）。所以在登录 fde2e 应用的时候，这个授权步骤
   也是可以选择不同的用户的。」随后澄清：「account 同时登录多个 FDE2E 账户，不代表多个账户可以同时登录，
   而是说可以按需切换」「可以同时挂载多个账户，方便切换。你参考 Google 就知道了」——即 Google 式多账号：
   同一浏览器可挂载多个 FDE2E 账户（`hive_accounts` Cookie + `hive_session` 指向当前活跃），可随时切换；
   hive 登录时先选账户（可「使用其他账号登录」）再经**授权确认页**，用户点「允许」后才签发 `sso_code`。

现状：`apps/web` 的 `RedirectIfAuthenticated`（登录页）/`RequireAuth`（accounts 带 `redirectTo`）在已登录
时立即 `SsoRedirectGate` → `POST /api/auth/sso/issue` 自动签发 `sso_code` 并无提示地整页跳转 hive；
`LoginForm` 登录成功后同样自动签发跳转；没有账户选择、授权确认、取消或切换账户的任何界面；全站只有
单个 `hive_session` Cookie（一个浏览器同时只能一个 FDE2E 账户）；登出清空全站。

## What Changes

1. **accounts 多账户挂载（Google 式）**：
   - Cookie：新增 `hive_accounts`（HttpOnly、SameSite=Lax、Path=/、Secure 同会话策略；值＝逗号分隔的
     ≥2 挂载账号的 accounts 会话 token 列表，上限 5，超限淘汰最旧；**只存 token 不存账号信息**）。`hive_session`
     仍为活跃会话 token（现有会话解析路径不变）。全部 accounts 登录入口（密码、通行密钥、邮箱验证码、
     注册自动登录、邀请注册）在签发新会话时 MUST 同步把 token 追加进 `hive_accounts` 并置为活跃。
   - 登出：`POST /api/auth/logout` 只吊销当前 `hive_session` 对应会话并从 `hive_accounts` 移除该 token
     （其它挂载账户保留；若仍有其它账户则无需清空全部——前端登出后回登录页可账户选择）。
   - 新端点：`GET /api/auth/accounts`（requires accounts 会话? 实际上应允许无 hive_session 时用 hive_accounts
     枚举？简化：需要任一有效 `hive_accounts` 条目；返回 `items:[{accountId, username, displayName, active}]`，
     只含有效（未过期、未吊销、未封禁、audience=accounts）的挂载账户，`Cache-Control: no-store`；未挂载任何
     有效账户返回 `{items:[]}`；不泄露 token/邮箱/能力）。`POST /api/auth/switch {accountId}`（accounts 会话或
     经 hive_accounts 有效项；将该 accountId 对应的挂载 token 设为 `hive_session` Cookie、重排列表、写审计
     `session.switch`，返回 `{ok:true, account:{...}}`；目标不在挂载列表/无效 → 404 `E_NOT_FOUND`）。
   - 切换 UI：`/switch-account` 页（账户选择器：头像首字母/displayName/username/当前标记 + 「使用其他账号登录」→
     `/login`；点击账户 `POST /api/auth/switch` 后回首页或保留的 `next` 目标）；accounts 账户菜单（`AccountMenu`）
     增「切换账号」（→ `/switch-account`）与「添加账号」（→ `/login`）；`/login` 无 `redirectTo` 且 `hive_accounts`
     有账户时展示账户选择（同 `/switch-account` 组件）与「使用其他账号登录」，无挂载账户展示登录表单（现有行为）；
     hive 管理端 `AccountMenu` 增「切换账号」→ `https://account.fde2e.com/login?redirectTo=<当前 hive URL>`。
   - 前端 Cookie 感知：`hive_accounts` 为 HttpOnly，前端读不到 → 用 `GET /api/auth/accounts` 判断挂载账户。
2. **FDE2E 应用登录的刚性授权确认流程（取代自动跳转）**：
   - 删除 `POST /api/auth/sso/issue`（Alpha 零兼容）；新增 `POST /api/auth/sso/consent {redirectTo}`（accounts
     浏览器会话，机器凭据 403）＝显式用户「允许」后签发 `sso_code`：校验 redirectTo 白名单（复用现有
     `validateSSORedirectTo`）、账号 internal（human 与 agent）active 非 mustChangePassword（否则 403「当前账号不能进入
     Hive 管理端」+ `sso.issue.fail` 审计）、写 `sso.consent.approve` 审计（含 redirectTo/target/audience/
     accountId）、复用 `InsertSSOCode`（code ≥32B 随机、只存 sha256、TTL 60s、绑定 accountId+redirectTo+
     target=hive）；返回 `{ssoCode}`（no-store）。新增 `POST /api/auth/sso/consent/deny {redirectTo}`（accounts
     浏览器会话）写 `sso.consent.deny` 审计（失败/拒绝）并返回 `{ok:true}`；不签发 code。
   - `POST /api/auth/sso/exchange`：匿名白名单（保持）+ 限流 + 单次消费 + 校验账号 `realm=internal &&
     status=active && !mustChangePassword`（human 与 agent 均可） → 建 audience=hive 会话（与 feat-accounts-hive-app
     的「所有 internal 账号（human/agent）放开」一致：**与在飞 change `feat-accounts-hive-app` 同一口径**，合并时以
     「internal（human/agent）active 非 mustChange」为准，不要求 role=admin）。
   - 前端授权流程（accounts 路由）：新增 `/authorize` 页（`AuthorizePage`，保留 query，如 `?redirectTo=<hive URL>&next=…`）
     展示授权确认：所选账户（头像/displayName/username）、「授权 Hive 使用你的 FDE2E 账号」、权限项
     列表（消费级白话：名字与用户名；以所选账户登录 Hive 管理端）、按钮「允许」（实心主按钮）、「取消」、
     「切换账号」（→ `/switch-account?redirectTo=...` 或账户选择态）/「使用其他账号登录」（→ `/login?redirectTo=...`）；
     点「允许」→ `POST /api/auth/sso/consent` → `assignExternal(appendSsoCode(absoluteRedirectTo, ssoCode))`；
     点「取消」→ `POST /api/auth/sso/consent/deny` → 跳 `hiveOrigin()+"/login?auth=denied"`（hive 登录页显示
     「已取消授权，未授予访问」提示）；失败/403 显示可读错误不跳转。
   - **所有带 `redirectTo` 到 hive 的入口 MUST 先走授权**，禁止自动签发跳转：`RedirectIfAuthenticated`（拦截
     `/login`、`/register`、`/forgot-password` 带 redirectTo 的已登录访问）→ 经 `/authorize`（或 `/switch-account`
     若有多挂载账户且未选定）；`RequireAuth`（accounts 路由带 redirectTo 的已登录访问）→ 同样到 `/authorize`；
     `LoginForm` 登录成功且带 redirectTo → navigate(`/authorize?redirectTo=…`)，不再自动 `ssoIssue`；
     Passkey 登录成功路径同；`SsoRedirectGate` 旧组件改为/替换为授权流程入口（保留组件名或改名并在报告中说明；
     测试同步）。hive 登录页 `HiveLoginPage` 读 `?auth=denied` 显示提示（Alert）；其未登录主按钮继续跳
     `account.fde2e.com/login?redirectTo=<hive URL>`。
   - hive `SsoExchangeGate` 不变（仍消费 `?sso_code=` 换会话）；`HiveLoginPage` 已登录分支不变。
   - 机器凭据不可调用 consent/deny（403）；`consent` 必须要求 accounts 受众会话（hive 会话调用 403）。
3. **审计/标签**：`audit.Summary` 加 `sso.consent.approve`（"授权登录 Hive 管理端"）、`sso.consent.deny`
   （"拒绝授权登录 Hive 管理端"）、`session.switch`（"切换账号"）；humanize 标签同步；`security_audit.go`
   `auditMetaReadAllowlist` 补 `fromAccountId`（已存在？grep；缺则补）等新键并测试。
4. **CLI 投影**：`auth-sso-issue` 从 `cli_operations.go` 删除；新增 `auth-sso-consent`、`auth-sso-consent-deny`、
   `auth-accounts-list`、`auth-account-switch` 全部 `browser(reason…)` + 相邻 `// hive-cli:ignore:` 注释；
   `server/api/openapi.json` 重新 emit + `cli gen`；OpenAPI 描述更新。
5. **规格 delta**：`account-realms`（MODIFIED 统一登录中心与双入口 Host 分流 / Hive 登录跳转与 SSO 换取会话
   / 跨域会话与受众隔离 + ADDED 授权页面文案与取消）、`account-sessions`（ADDED 新 capability：多账户挂载、
   账户选择与切换界面、授权确认流程与 consent 端点）。

## Capabilities

### Added Capabilities
- `account-sessions`: accounts 多账户挂载（`hive_accounts`）+ `/api/auth/accounts`/`/api/auth/switch`/`/switch-account` 切换界面 + FDE2E 应用授权确认流程（consent/deny 端点、`/authorize` 页）。

### Modified Capabilities
- `account-realms`: 带 `redirectTo` 不再自动签发 `sso_code`（必须经授权确认）；`sso/issue` 删除、`sso/consent` 新增；exchange 校验 internal（human/agent，与 feat-accounts-hive-app 同口径）。

## Impact

- 后端：`server/internal/session/session.go`（多账户 Cookie 名 `hive_accounts` 常量/序列化/解析 helper）、`server/internal/httpapi/auth.go`（login/register 成功：追加 hive_accounts Cookie；logout 只移除当前并吊销）、`auth_flows.go`（邮箱验证码登录）、`auth_email.go`、`auth_webauthn.go`、注册登录各处 SetCookie 点（grep `a.sessions.Cookie(` 全部点：登录/注册/邀请注册/通行密钥/邮箱登录/SSO exchange——**只有 accounts 受众会话追加 `hive_accounts`；SSO exchange 产生 hive 会话不追加**）；`auth_sso.go`（删 ssoIssue 操作、增 consent/deny；exchange 校验；`middleware.go` 的 `publicAPIPaths`/`optionalSessionPaths` 需要：`/api/auth/sso/consent` 需 accounts 会话（受保护默认）；`/api/auth/accounts` 需自定义读取 `hive_accounts` 的多 token 校验——它不能被单会话 sessionMiddleware 401 挡住当 hive_session 过期但 hive_accounts 有有效 token 时。需设计：在 `sessionMiddleware` 对 `/api/auth/accounts` 与 `/api/auth/switch` 的处理，或把它们的鉴权放进 handler 自身而非 sessionMiddleware——`/api/auth/accounts` 可匿名（无会话返回空 items，安全：只返回有效挂载 token 对应账号的非敏感档案，没有 cookie 无法伪造）；`/api/auth/switch` 可放 `optionalSessionPaths` 由 handler 读 `hive_accounts` 校验。注意 `isAccountsAudiencePath` 对 `/api/auth/*` 默认 accounts-only；`auth_sso_consent` 路径在 `/api/auth/` 下 → 非 public/login-host 的 `/api/auth/*` 是 accounts-only（hive 会话调用会 403，机器凭据需 handler 拒 403）。`/api/auth/accounts` 与 `/api/auth/switch` 必须在 sessionMiddleware 对单会话可选的路径或 handler 自管——注意 fail-closed protected list 从 huma 操作派生：所有非 publicAPIPaths 操作都 required 会话（单会话）。**方案**：把 `/api/auth/accounts` 加入 `publicAPIPaths`（匿名；handler 内部 `GET` 自读 `hive_accounts` Cookie 校验各 token（sessions.Lookup）；无效 token 静默过滤；无 cookie → []）和 `/api/auth/switch` 也加入 `publicAPIPaths`（handler 自读 Cookie 与 Body；但机器凭据/无 Cookie 时 401/404）；注意加入 public 后 `enforceSessionAudience` 不执行（无——sessionMiddleware 直接 next，不解析会话！）——所以 handler 内需要自己 `sessions.Lookup` 校验 token、检查 audience=accounts、banned；不得依赖 SessionFromContext。**这是关键设计点，务必在报告中说明并在测试覆盖（匿名调 switch → 401/404；伪造 token → 404；external 账号切换 OK（accounts 受众）；hive 会话 cookie 不参与）**。另外 `/api/auth/logout` 在 `optionalSessionPaths`，sessionMiddleware 会解析 hive_session；logout handler 需读 `hive_accounts` cookie 移除当前 token 并保留其他，设置新 `hive_session`（取剩下第一个有效）或清除（无剩余时）——并返回两/三个 Set-Cookie（huma 单 SetCookie header 字段：现有 `SetCookie string header:"Set-Cookie"`；多 Cookie 需要 `SetCookies []string header:"Set-Cookie"` 或改用 raw response？）**huma 多个同头 Set-Cookie**：huma 支持切片 header 字段（`SetCookies []string `header:"Set-Cookie"``）会 `AppendHeader` 多条。请读 huma 的输出 header 写逻辑（huma.go `outHeaders.Every`：切片时 AppendHeader）并在 auth logout output 用切片（注意现有 `SetCookie string` 字段名/响应 schema 变更——openapi emit）。或者仅用单 `Set-Cookie: hive_session` 清除 + 对 `hive_accounts` 需要再一条；切片是正解。
- 前端：`lib/api.ts`（`myAccounts`、`switchAccount`、`ssoConsent`、`ssoConsentDeny`；删 `ssoIssue`）、`lib/hooks.ts`（`useMyAccounts`、`useSwitchAccount`、`useSsoConsent`、`useSsoConsentDeny`；删 `useSsoIssue`）、`routes/account-switcher.tsx`（账户选择器组件，Google 式：账户列表卡 + 「使用其他账号登录」）、`routes/switch-account-page.tsx`、`routes/authorize-page.tsx`（授权确认页）、`routes/hive-login-page.tsx`（`?auth=denied` 提示）、`routes/sso-redirect-gate.tsx`（改为授权流程入口或移除）、`routes/guards.tsx`（`RequireAuth` / `RedirectIfAuthenticated` 的 redirectTo 已登录分支 → 导航到 `/authorize` 而非 SsoRedirectGate）、`components/blocks/login-form.tsx`（成功带 redirectTo → navigate `/authorize`；删除 ssoIssue 自动调用）、`components/blocks/passkey-login-button.tsx`（若它自身处理登录成功——检查 `passkey-login-button.tsx` 里的 redirectTo 逻辑）及其他 login 成功处理（grep `ssoIssue`/`useSsoIssue` 全仓）、`components/blocks/account-menu.tsx`（accounts 菜单「切换账号」「添加账号」；hive 菜单「切换账号」）、`router.tsx`（accounts 增 `/switch-account`、`/authorize` 路由；`isAccountsAudiencePath` 相关守卫）、`lib/entry.ts`（可能需要 `hiveLoginUrlFor` 保持；新增 `hiveAuthorizeUrl`?）、测试（`sso-redirect-gate.test.tsx`、`login-form` 相关测试、`account-menu.test.tsx`、`router.test.tsx`、`hive-login-page.test.tsx`、`guards.test.tsx`、新增 `account-switcher.test.tsx`、`authorize-page.test.tsx`、`switch-account-page.test.tsx`、`lib/api.test.ts`）。
- 部署：无 nginx 变更（`/api/auth/accounts`、`/api/auth/switch`、`/api/auth/sso/consent` 均在 accounts host 的 `/api/` 反代内；hive host 的 `/api/auth/*` 仍 404？hive vhost 是否转发 `/api/` 到同一 API？按现状 hive 页面调用的 `/api/auth/sso/exchange` 是 hive host → API 必须接受 hive host 的 `/api/auth/sso/exchange`（publicAPIPaths）。`/api/auth/consent` 从 accounts host 调用即可；`/api/auth/accounts`/switch 在 accounts 域调用。无需 nginx 改动，但请核对 nginx 配置（`deploy/hive/nginx/*.conf`）确认 `/api/auth/sso/consent` 在 account vhost 正则被反代（`location /api/`）。）
- 规格：account-realms MODIFIED×3 + ADDED 1、account-sessions ADDED（3 requirements）。

## Non-Goals

- 不实现真正的多会话并发（同一时刻活跃会话仍唯一：`hive_session` 单 Cookie）；`hive_accounts` 只是挂载列表。
- 不回改 feat-accounts-hive-app 的「hive 对 internal 账号开放」口径（本 change 的 consent 校验与该口径一致：internal human/agent active 非 mustChange）。
- 不做「记住此设备/下次免确认」：每次 hive 登录都需重新经授权确认。
- 不做第三方 OIDC 授权页（`/oauth/authorize/consent`）的改动（仅 FDE2E 应用即 hive 的 redirectTo 流程）。
- 不做账户头像/记住账号密码浏览器 autofill 的特殊处理；`hive_accounts` 不存账号档案。
