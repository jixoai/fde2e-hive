# account-sessions Specification (delta: feat-accounts-multi-session-consent)

## Purpose

accounts 域多账户挂载与切换（Google 式：同一浏览器可同时挂载多个 FDE2E 账户、按需切换）以及登录 FDE2E 应用（hive）时的刚性授权确认流程（账户选择 → 授权确认 → 显式允许才签发 sso_code）。

## ADDED Requirements

### Requirement: accounts 多账户挂载

accounts 域 SHALL 支持同一浏览器挂载多个 FDE2E 账户（Google 式）：`hive_accounts` Cookie（HttpOnly、SameSite=Lax、Path=/）存已挂载 accounts 会话 token 列表（上限 5，超限淘汰最旧；不存账号档案），`hive_session` 指向活跃账户；任何 accounts 登录成功 MUST 追加新会话 token 并置为活跃（同账号不重复）。登出 MUST 只吊销并移除当前账户，保留其它挂载账户。`GET /api/auth/accounts` MUST 列出有效（未过期/未吊销/未封禁、audience=accounts）挂载账户的公开档案 `{accountId, username, displayName, active}`；`POST /api/auth/switch {accountId}` MUST 仅切换到挂载列表内有效账户并写 `session.switch` 审计。

#### Scenario: 挂载第二个账户后列表含两个账户

- **WHEN** 浏览器先以账户 A 登录 accounts，再经登录页以账户 B 登录（或经授权流程「使用其他账号登录」）
- **THEN** `/api/auth/accounts` 返回 A 与 B（当前活跃为 B）；`hive_accounts` Cookie 含两个 token；A 的会话仍有效

#### Scenario: 切换账户

- **WHEN** 已挂载 A 与 B 的浏览器 `POST /api/auth/switch {accountId: A}`
- **THEN** `hive_session` 变为 A 的会话；随后 `/api/auth/me` 返回 A；写 `session.switch` 审计（meta 含 fromAccountId/toAccountId）；切到未挂载/伪造/已登出账户返回 404

#### Scenario: 登出仅移除当前账户

- **WHEN** 挂载 A、B（活跃 B）时调用 `POST /api/auth/logout`
- **THEN** B 的会话被吊销且 B 从 `hive_accounts` 移除；A 仍在列表中且可经 `/api/auth/switch` 或登录页账户选择器继续使用

### Requirement: 账户选择与切换界面

accounts 域 MUST 提供 Google 式账户选择与切换：`/switch-account` 页展示已挂载账户列表（首字母头像/名字/用户名、当前账号标记）+「使用其他账号登录」（跳 `/login`）；accounts 顶栏账户菜单 MUST 含「切换账号」（→ `/switch-account`）与「添加账号」（→ `/login`）；`/login` 在无 `redirectTo` 且已挂载账户存在时 SHOULD 展示账户选择（含「使用其他账号登录」），无挂载账户时展示登录表单。hive 管理端账户菜单 MUST 含「切换账号」：跳 `https://account.fde2e.com/login?redirectTo=<当前 hive 页面>` 经授权流程选择另一账户后以新账户的 hive 会话返回。账户选择界面 MUST 使用消费级白话与 lucide 单色，不出现内部术语。

#### Scenario: 从 accounts 账户菜单切换账户

- **WHEN** 用户打开 accounts 账户菜单点「切换账号」
- **THEN** 进入 `/switch-account` 看到所有已挂载账户，点另一账户即切换活跃账户并回到首页（不要求重新输入密码）；点「添加账号」进入登录表单

#### Scenario: 从 hive 管理端切换账户

- **WHEN** 用户在 hive 管理端账户菜单点「切换账号」
- **THEN** 跳到 `account.fde2e.com/login?redirectTo=<当前 hive URL>`；经账户选择与授权确认（「允许」）后带着新账户的 `sso_code` 回到该 hive 页面，hive 会话替换为新账户

### Requirement: FDE2E 应用授权确认流程与 consent 端点

accounts 处理来自 FDE2E 应用（hive）的 `redirectTo` 登录请求 MUST 走刚性授权流程，禁止自动签发 `sso_code` 跳转：先选账户（可「使用其他账号登录」）再授权确认页；仅用户显式点「允许」后前端调 `POST /api/auth/sso/consent {redirectTo}` 签发一次性 `sso_code`（校验 internal（human 与 agent）active 非 mustChange、redirectTo 白名单；写 `sso.consent.approve` 审计）。`POST /api/auth/sso/consent/deny` 写拒绝审计不签发。原 `POST /api/auth/sso/issue` MUST 删除（Alpha 零兼容）。每次 hive 登录 MUST 重新确认。

#### Scenario: 选择已挂载账户 A 并允许

- **WHEN** 浏览器已挂载 A（active）与 B，访问 hive 登录跳转的 `account.fde2e.com/login?redirectTo=<hive /tunnels>`，选择 A（无需密码），在授权确认页点「允许」
- **THEN** 前端 POST `/api/auth/sso/consent {redirectTo}` → 200 `{ssoCode}`；跳 `<hive>/tunnels?sso_code=…`；hive `/api/auth/sso/exchange` 建 hive 会话；审计含 `sso.consent.approve`、`sso.exchange`；没有自动跳转发生（页面必须出现账户选择/授权确认）

#### Scenario: 使用其他账号登录并授权

- **WHEN** 授权流程中点「使用其他账号登录」，以 internal 账号 C 登录后进入授权确认页并点「允许」
- **THEN** C 被挂载加入 `hive_accounts` 并成为活跃账户，接着显示 C 的授权确认页；允许后签发绑定 C 的 `sso_code`；hive 会话为 C

#### Scenario: 取消授权与不足权限账号

- **WHEN** 用户在授权确认页点「取消」，或以 external 账号点击「允许」
- **THEN** 取消：不签发 sso_code，写 `sso.consent.deny` 审计，hive 登录页显示「已取消授权」；external 允许：403 可读错误「当前账号不能进入 Hive 管理端」并写 `sso.issue.fail`，停留 accounts 不跳转

#### Scenario: 被封禁账号点击允许

- **WHEN** 已登录 accounts 的账号被封禁后，其会话调用 `POST /api/auth/sso/consent {redirectTo}`
- **THEN** 全局会话门在进入 consent handler 之前返回 401 `E_ACCOUNT_BANNED`；不签发 sso_code，不写 `sso.issue.fail` 审计（consent handler 未被执行）

#### Scenario: 不经过确认不能取得 sso_code

- **WHEN** 客户端直接调用已删除的 `POST /api/auth/sso/issue`，或未获用户确认的 API 路径都只能调用 consent 端点本身（需显式用户动作的前端流程）
- **THEN** `POST /api/auth/sso/issue` 返回 404/405（不再存在）；sso_code 唯一签发入口为 `POST /api/auth/sso/consent`
