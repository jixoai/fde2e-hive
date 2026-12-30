# webauthn Specification

## Purpose
账号安全页 Passkey 凭据管理、登录页 Passkey 登录与 passkey 与账号绑定/审计的完整能力面（change phase2-hive-auth）。

## Requirements

### Requirement: Passkey 登录

统一登录中心 account.fde2e.com SHALL 提供匿名 `POST /api/auth/webauthn/login/begin`（可选 `identifier`；为空走 discoverable 凭证，非空按用户名/邮箱下发 allowCredentials）与 `POST /api/auth/webauthn/login/finish`（body `{ceremonyId, credential, identifier?}`）。begin MUST 返回 no-store 的 `ceremonyId` 与 `CredentialAssertion` 选项；ceremony MUST 仅存哈希、加密 SessionData、5 分钟过期、一次性消费。finish MUST 校验签名、凭据归属、signCount 回退拒绝与账号 active（含初始密码过期门）；成功 MUST 建立 accounts 域会话并同事务写 `login.webauthn.ok` 审计，失败统一 401 并写 `login.fail`。

#### Scenario: Passkey 注册后登录
- GIVEN 账号已在 accounts 域注册一个 Passkey 凭据
- WHEN 调用 login/begin（带或不带 identifier）并提交有效 assertion 到 login/finish
- THEN 返回 200 与 accounts 域会话 Cookie，`login.webauthn.ok` 审计落库，凭据 signCount/last_used_at 更新。

#### Scenario: ceremony 一次性与重放拒绝
- GIVEN 已消费或过期的 ceremonyId
- WHEN 再次调用 login/finish
- THEN 返回 401，不建立会话。

#### Scenario: signCount 回退拒绝
- GIVEN 已存凭据 signCount 为 5
- WHEN finish 返回 signCount ≤ 5
- THEN 返回 401 并写 `login.fail` 审计，不建立会话。

#### Scenario: 初始密码过期账号 Passkey 登录被拒
- GIVEN 账号初始密码已过期但已注册 Passkey
- WHEN 用 Passkey 完成 login/finish
- THEN 返回 403 E_INITIAL_PASSWORD_EXPIRED，不建立会话并写失败审计。

#### Scenario: 未知账号防枚举
- GIVEN 不存在的 identifier 或无凭据账号
- WHEN 调用 login/begin 与 finish
- THEN 响应与凭据校验失败不可区分（统一 401）。

#### Scenario: 存量 hive RP 凭据迁移为不可用

- GIVEN 存量 `webauthn_credentials.rp_id='hive.fde2e.com'` 的凭据在 RP 改为 accounts 后
- WHEN 账号在 accounts 域查看凭据列表或尝试用其登录
- THEN 列表不展示不可用凭据（或标注需重新注册）且登录被拒统一 401；写迁移审计，引导在 accounts 域重新注册 Passkey

### Requirement: Passkey 登录受众与 hive 换票

internal human、external human 与 internal agent 账号均可注册并使用 Passkey；hive 管理端仅通过 accounts 登录（含 Passkey）后经一次 code 换取 host-only hive 会话，hive 自身 MUST NOT 提供 Passkey 端点；`realm` 与角色约束仍 MUST 由 accounts 会话与后续换票校验。

#### Scenario: 普通用户与企业账号都可用

- GIVEN `realm='external'` 人类客户账号与 `realm='internal'` 员工账号各自在 accounts 域注册 Passkey
- WHEN 各自使用 Passkey 登录
- THEN 均返回 200 并建立 accounts 域会话；internal admin 账号可按既有登录跳转换取 hive 管理会话，external 客户不获得 hive 管理会话。

#### Scenario: Hive 登录跳转经 accounts Passkey

- GIVEN 未登录 internal admin 访问 hive.fde2e.com 且浏览器支持 WebAuthn
- WHEN hive 登录页点击「使用 FDE2E 账户登录」跳转 accounts 登录页并用 Passkey 完成登录
- THEN accounts 按回跳白名单签发一次性 `sso_code` 回跳 hive（`?sso_code=<code>`），hive `POST /api/auth/sso/exchange` 换取 host-only 管理会话；external 或非 admin 账号即使 Passkey 登录成功也不得换取 hive 会话

### Requirement: Passkey 凭据管理

account.fde2e.com SHALL 提供需会话的 `GET /api/auth/webauthn/credentials`（字段 id/name/createdAt/lastUsedAt/transports/backupEligible/backupState/凭据前缀，空数组非 null）与 `POST /api/auth/webauthn/register/begin|finish`、`POST .../credentials/{id}/rename`、`DELETE .../credentials/{id}`。写操作 MUST 校验凭据归属（他人或不存在 404）、名称 ≤64 字符并写审计；凭据管理 MUST 拒绝 API 令牌（403），仅接受 accounts 域浏览器会话（`sessions.audience='accounts'` 且请求 Host 为 accounts 域，hive 域会话调用返回 403）。

#### Scenario: 列出、命名与删除自己的凭据
- GIVEN 已登录 accounts 域的账号有两个 Passkey
- WHEN 调用列表、重命名其中一个、删除另一个
- THEN 列表反映最新名称与删除结果，审计记录对应事件。

#### Scenario: 未登录或跨账号拒绝
- GIVEN 匿名请求或另一账号的凭据 id
- WHEN 调用注册 begin 或重命名/删除
- THEN 未登录返回 401；跨账号操作返回 404 且凭据不变。

#### Scenario: API 令牌不能管理凭据
- GIVEN 携带本人账号 API 令牌（非浏览器会话）
- WHEN 调用凭据列表/注册/重命名/删除任一接口
- THEN 返回 403 E_FORBIDDEN，凭据不变。

### Requirement: WebAuthn RP 配置与禁用

WebAuthn Relying Party 默认由 `OIDC_ISSUER`（`https://account.fde2e.com`）派生（RPID=accounts host、RPOrigins=accounts origin），显式 `WEBAUTHN_RP_ID`/`WEBAUTHN_RP_ORIGINS` 仅作开发/覆盖，MUST 指向 accounts 域而非 hive 域；`WEBAUTHN_ENABLED=false` 时接口返回可读 503。

#### Scenario: RP 配置与禁用
- GIVEN 默认配置（RP 由 `OIDC_ISSUER=https://account.fde2e.com` 派生，RPID=accounts host，RPOrigins=accounts origin）
- WHEN 管理员设 `WEBAUTHN_ENABLED=false`，或显式 `WEBAUTHN_RP_ID` 且提供 `WEBAUTHN_RP_ORIGINS`（开发支持 localhost）
- THEN 禁用时 Passkey 接口返回可读 503 E_UNAVAILABLE；显式 RPOrigins 非法/越出 RPID 作用域或指向 hive 域时启动校验报错而非静默禁用。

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
