# webauthn Specification (delta: fix-hive-login-entry)

## MODIFIED Requirements

### Requirement: 登录页与账户安全页的 Passkey UI

account.fde2e.com 登录页 SHALL 在浏览器支持 WebAuthn 时显示「使用通行密钥（Passkey）登录」，不支持时给出明确原因并禁用；accounts 用户端账户安全页 SHALL 提供「通行密钥」管理卡（加载/空/错误/不支持/成功五态），支持添加、内联重命名与带确认的删除，并展示名称、创建时间、最后使用时间与备份徽标。hive.fde2e.com 登录页 MUST 仅提供「使用 FDE2E 账户登录」入口跳转 accounts 登录并保留 `redirectTo`，不提供独立 Passkey/密码登录；Passkey 登录在 accounts 登录页完成，登录后经 SSO 回跳换取 hive 管理会话。

#### Scenario: 登录页 Passkey 登录

- GIVEN 支持 WebAuthn 的浏览器
- WHEN 在 accounts 登录页点击「使用通行密钥（Passkey）登录」并完成浏览器提示
- THEN 建立 accounts 域会话并按 `mustChangePassword` 跳转；若来自 hive `redirectTo` 则完成回跳换取 hive 管理会话。

#### Scenario: 不支持时明确原因

- GIVEN 浏览器无 `window.PublicKeyCredential`
- WHEN 打开 accounts 登录页或账户安全页
- THEN 按钮/添加被禁用并显示明确的不支持原因。

#### Scenario: Hive 登录页不提供 Passkey 直登

- GIVEN 未登录 internal admin 访问 hive.fde2e.com
- WHEN 打开 Hive 登录页
- THEN 仅见「使用 FDE2E 账户登录」入口（跳 `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`）；hive 域不渲染 Passkey/密码表单，Passkey 登录在 accounts 登录页完成后经 `?sso_code=` 回跳换取 hive 管理会话。
