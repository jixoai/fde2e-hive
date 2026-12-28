# webauthn Specification

## Purpose
账号安全页 Passkey 凭据管理、登录页 Passkey 登录与 passkey 与账号绑定/审计的完整能力面（change phase2-hive-auth）。

## Requirements

### Requirement: Passkey 登录

Hive SHALL 提供匿名 `POST /api/auth/webauthn/login/begin`（可选 `identifier`；为空走
discoverable 凭证，非空按用户名/邮箱下发 allowCredentials）与 `POST /api/auth/webauthn/login/finish`
（body `{ceremonyId, credential, identifier?}`）。begin MUST 返回 no-store 的 `ceremonyId` 与
`CredentialAssertion` 选项；ceremony MUST 仅存哈希、加密 SessionData、5 分钟过期、一次性消费。
finish MUST 校验签名、凭据归属、signCount 回退拒绝与账号 active（含初始密码过期门）；成功 MUST
建立 Hive 会话并同事务写 `login.webauthn.ok` 审计，失败统一 401 并写 `login.fail`。

#### Scenario: Passkey 注册后登录
- GIVEN 账号已注册一个 Passkey 凭据
- WHEN 调用 login/begin（带或不带 identifier）并提交有效 assertion 到 login/finish
- THEN 返回 200 与 Hive 会话 Cookie，`login.webauthn.ok` 审计落库，凭据 signCount/last_used_at 更新。

#### Scenario: ceremony 一次性与重放拒绝
- GIVEN 已消费或过期的 ceremonyId
- WHEN 再次调用 login/finish
- THEN 返回 401，不建立会话。

#### Scenario: signCount 回退拒绝
- GIVEN 已存凭据 signCount 为 5
- WHEN finish 返回 signCount ≤ 5
- THEN 返回 401 并写 `login.fail` 审计，不建立会话。

#### Scenario: 普通用户与企业账号都可用
- GIVEN `kind='user'` 普通用户与 `kind='personal'` 企业账号各自注册 Passkey
- WHEN 各自使用 Passkey 登录
- THEN 均返回 200 并建立会话。

#### Scenario: 初始密码过期账号 Passkey 登录被拒
- GIVEN 账号初始密码已过期但已注册 Passkey
- WHEN 用 Passkey 完成 login/finish
- THEN 返回 403 E_INITIAL_PASSWORD_EXPIRED，不建立会话并写失败审计。

#### Scenario: 未知账号防枚举
- GIVEN 不存在的 identifier 或无凭据账号
- WHEN 调用 login/begin 与 finish
- THEN 响应与凭据校验失败不可区分（统一 401）。

### Requirement: Passkey 凭据管理

Hive SHALL 提供需会话的 `GET /api/auth/webauthn/credentials`（字段 id/name/createdAt/lastUsedAt/
transports/backupEligible/backupState/凭据前缀，空数组非 null）与 `POST /api/auth/webauthn/register/begin|finish`、
`POST .../credentials/{id}/rename`、`DELETE .../credentials/{id}`。写操作 MUST 校验凭据归属（他人或不存在 404）、
名称 ≤64 字符并写审计；凭据管理 MUST 拒绝 API 令牌（403），仅接受浏览器会话。

#### Scenario: 列出、命名与删除自己的凭据
- GIVEN 已登录账号有两个 Passkey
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

#### Scenario: RP 配置与禁用
- GIVEN 默认配置（RP 由 OIDC issuer 派生，RPID=issuer host，RPOrigins=issuer origin）
- WHEN 管理员设 `WEBAUTHN_ENABLED=false`，或显式 `WEBAUTHN_RP_ID` 且提供 `WEBAUTHN_RP_ORIGINS`（开发支持 localhost）
- THEN 禁用时 Passkey 接口返回可读 503 E_UNAVAILABLE；显式 RPOrigins 非法/越出 RPID 作用域时启动校验报错而非静默禁用。

### Requirement: 登录页与账户安全页的 Passkey UI

Hive 控制台登录页 SHALL 在浏览器支持 WebAuthn 时显示「使用通行密钥（Passkey）登录」，
不支持时给出明确原因并禁用；`/account` SHALL 提供「通行密钥」管理卡（加载/空/错误/不支持/
成功五态），支持添加、内联重命名与带确认的删除，并展示名称、创建时间、最后使用时间与
备份徽标。

#### Scenario: 登录页 Passkey 登录
- GIVEN 支持 WebAuthn 的浏览器
- WHEN 点击「使用通行密钥（Passkey）登录」并完成浏览器提示
- THEN 建立会话并按 `mustChangePassword` 跳转。

#### Scenario: 不支持时明确原因
- GIVEN 浏览器无 `window.PublicKeyCredential`
- WHEN 打开登录页或 `/account`
- THEN 按钮/添加被禁用并显示明确的不支持原因。
