# oidc-provider Specification

## Purpose

让 Hive 成为 Echo 及第三方应用统一接入的标准 OpenID Connect Provider：以固定 issuer 提供
Discovery/JWKS/authorize/token/userinfo/revoke/introspect/logout，授权码单次且短时有效，
public client 强制 PKCE S256，confidential client 校验 secret；账号停用、改密、撤销授权与
浏览器登出通过 RP-Initiated Logout、令牌撤销和 OIDC Back-Channel Logout 及时传播，
让各 RP 在分钟级内失效本地会话。

## Requirements

### Requirement: 标准 OIDC Provider

Hive SHALL 在统一登录中心 issuer `https://account.fde2e.com` 提供 OIDC Core 1.0 + OAuth 2.1 + PKCE Provider：Discovery、JWKS、authorize、token、userinfo、revoke、introspect、logout（Alpha 零兼容下从 `https://hive.fde2e.com` 一次性切换，不长期保留双 issuer）。授权码 MUST 单次、5 分钟过期；redirect URI MUST 精确匹配；public client MUST 使用 PKCE S256；confidential client MUST 校验 secret hash。协议 MUST 由成熟库实现，不得手写签名/状态机。

#### Scenario: Authorization Code + PKCE

- **WHEN** 标准 client 以 `response_type=code`、合法 redirect、state/nonce、PKCE S256 发起授权并同意
- **THEN** 返回 code；client 以 code+verifier 换得 access/refresh/ID token；userinfo 返回 `sub/email/email_verified`
- **AND** code 再次兑换失败；错误 verifier 失败

#### Scenario: 非法 redirect/state/nonce

- **WHEN** redirect URI 不在注册列表、state/nonce 不匹配或缺失
- **THEN** 请求被拒；不发放 code/token；写审计

### Requirement: realm_scope 隔离与账号 realm 校验

同一套 Provider MUST 按 client 的 `realm_scope`（internal/external/both）与账号 realm 隔离：internal 业务 client（如 Echo）与 external 应用 client（Chat、Dive、TokenAPI 等）分别注册，`realm_scope=internal` 仅 internal、`external` 仅 external、`both` 两者均可用（按 client 清单回填：Echo=internal、chat-web=both、Dive/TokenAPI 内部与外部都用则 both）。授权 MUST 校验账号 realm 与 client `realm_scope` 匹配，不匹配 MUST 拒绝且不发放 code/token；刷新（refresh_token）、introspect 与换票 MUST 重复同一校验；外部账号 MUST NOT 通过任何 client 获得 internal API 的会话或权限。

#### Scenario: 外部账号与内部 client 隔离

- **WHEN** external 账号试图通过 `realm_scope=internal` 的业务 client 授权
- **THEN** 拒绝并发错误，不发放 code/token；写审计

#### Scenario: 内部账号与外部 client 隔离

- **WHEN** internal 账号试图通过 `realm_scope=external` 的应用 client 授权（该 client 非 both）
- **THEN** 拒绝并发错误，不发放 code/token；写审计

### Requirement: 身份 claims

ID token/userinfo SHALL 使用 `sub` = Hive account UUID；`email`/`email_verified` 来自
`account_emails` 的 active 主邮箱；`name` 来自 display_name；`preferred_username` 为 username。
邮箱未验证/停用 MUST NOT 返回 `email_verified=true`。不得把邮箱作为 `sub`。

#### Scenario: 邮箱停用

- **WHEN** 账号主邮箱被停用或删除
- **THEN** 新 token 不再返回该 email 或 `email_verified=false`；现有 refresh 被撤销

### Requirement: 同意与撤销

首次授权 SHALL 展示 consent（scopes/客户端）；拒绝返回 `access_denied`；consent 可记录/撤销。
Hive 改密、封禁、邮箱停用 SHALL 撤销该账号的 access/refresh token；introspect SHALL
返回 `active=false`。目标传播延迟 ≤5 分钟。同意页（`/oauth/authorize/consent`）MUST 呈现
应用图标（`clientId` 映射图标库，未知 client 走字形 tile）、应用名与回跳域名、当前账号行、
带图标的权限项、安全脚注与吸底「拒绝 / 允许」动作区；文案 MUST 为消费级白话，MUST NOT 出现
`clientId`、OIDC、scope 等内部术语。`alreadyApproved=true` 时 MUST 提示先前已允许且本次仍需确认。

#### Scenario: 拒绝授权

- **WHEN** 用户在 consent 页拒绝
- **THEN** 302 回 redirect_uri 带 `error=access_denied&state=...`；不发 code；写审计

#### Scenario: 封禁传播

- **WHEN** 管理员封禁账号后 client refresh/introspect
- **THEN** 返回 invalid_grant/active=false；Echo/第三方无法继续使用

#### Scenario: 同意页展示应用图标与账号行

- **WHEN** 已登录用户打开第三方应用的授权同意页
- **THEN** 卡片展示应用图标（chat-web → 官方图标库 `chat` 母图；未知 client → lucide 字形 tile）、应用名与回跳域名、当前登录账号（头像/名字/邮箱）与权限项，允许按钮为「允许」、拒绝按钮为「拒绝」（动作区视觉顺序与 DOM/tab 顺序一致，拒绝在前），附安全脚注

#### Scenario: 决定失败为终态时转入无效请求

- **WHEN** 点击「允许/拒绝」后服务端返回 404/409/410（请求不存在、已处理或已过期）
- **THEN** 页面转入「授权请求无效」错误态（含服务端人话原因与返回我的账号），不再渲染允许/拒绝按钮，不重复提交；5xx 仍为就地可重试错误

#### Scenario: 已允许过的应用仍强制确认

- **WHEN** 服务端 `alreadyApproved=true` 且用户打开同意页
- **THEN** 页面以信息性 `role=status`（非 `role=alert`）提示「你之前已允许过该应用」（本次仍需确认），不自动签发授权码

#### Scenario: 同意页加载失败可重试与无效请求

- **WHEN** 读取授权请求失败（5xx）或请求无效（缺 `request` / 404 过期 / 403 属于其它账号）
- **THEN** 加载态以 `role=status` + `aria-live=polite` 播报「正在读取授权请求」；5xx 呈现可重试错误态并可恢复；无效请求呈现「授权请求无效」错误态与返回入口，不渲染允许/拒绝

### Requirement: 客户端管理与 CLI 平价

admin SHALL 能注册/查看/更新/停用/轮换 OIDC client；client secret 只显示一次。
client 管理操作 MUST 默认暴露 CLI（`hive oauth clients ...`）并保留 CLI/API 平价；
authorize/consent 是 browser-only 例外并写 `hive-cli:ignore` 理由。client 注册 SHALL 声明
`realm_scope`（`internal | external | both`）；`oidc_clients` 迁移 MUST 新增 `realm_scope`
并回填存量 client（内部业务默认 internal、外部应用默认 external，按清单回填）；
管理 API/CLI MUST 校验 `realm_scope` 合法取值并写入审计，授权/换票时 MUST 校验账号 realm
与 client `realm_scope` 匹配（不匹配拒绝）。

#### Scenario: 注册 Echo client

- **WHEN** 管理员创建 public client `echo-web`（`realm_scope=internal`），redirect 精确为 Echo callback，scopes `openid profile email`
- **THEN** 返回 client_id（public 无 secret）；CLI/API 均可管理；authorize 只接受该 redirect

#### Scenario: 外部 client 拒绝 internal 账号

- **WHEN** admin 为 external 应用注册 client 并选择 `realm_scope=external` 后，internal 账号尝试授权
- **THEN** 授权被拒或不发放 token，写审计

#### Scenario: realm_scope 声明与回填校验

- **WHEN** 迁移执行或管理员创建/更新 client 时提交 `realm_scope`
- **THEN** 只接受 `internal|external|both`，非法值返回 400；迁移前导出全部存量 client 清单，非 chat-web 存量默认回填 internal 并写审计（管理员可逐个改 external|both），回填值可被授权/刷新/introspect 校验读取

#### Scenario: 旧 issuer 令牌一次性作废

- **WHEN** issuer 从 `https://hive.fde2e.com` 切换为 `https://account.fde2e.com` 的迁移执行
- **THEN** 一次性吊销全部旧 `oidc_access_tokens`/`oidc_refresh_tokens`/`oidc_authorization_codes` 并写审计；三表新增 `issuer` 列，新 token 写入当前 issuer，验证/刷新/introspect/exchange 只接受等于配置 accounts issuer 的 token，旧 issuer 签发的 token 返回 401/invalid_grant

### Requirement: 对接文档

仓库 SHALL 提供 `docs/identity/hive-oidc.md`，包含 discovery、端点、scopes/claims、
client 注册、PKCE 示例（curl/Go/TS）、token 校验、错误码、撤销、Echo 对接与设备 Key 边界；
并提供 conformance 测试矩阵/结果。

#### Scenario: 文档示例可运行

- **WHEN** 按文档用标准库对接 alpha issuer
- **THEN** 完成登录并校验 ID token；示例中的 issuer/client/redirect 与实际一致

### Requirement: Back-Channel Logout

Hive SHALL 在 discovery 声明 `backchannel_logout_supported=true` 与
`backchannel_logout_session_supported=true`；管理员 SHALL 能为 client 配置精确的 HTTPS
`backchannel_logout_uri`。账号登出、停用、改密或撤销授权时，Hive MUST 向该账号已授权且配置了
URI 的 client 异步 POST 签名 `logout_token`。Token MUST 含 `iss`、`aud`、`iat`、唯一 `jti`、
`sub`、标准 backchannel-logout `events`，有会话时含 `sid`，MUST NOT 含 `nonce`。
投递 MUST 5 秒超时、最多重试 3 次、4xx 不重试；MUST NOT 记录 token 明文；失败 MUST NOT 回滚
主事务。

#### Scenario: 停用账号通知 RP

- **WHEN** 管理员停用一个已授权 Echo 的账号
- **THEN** Echo 的 backchannel URI 收到含该 `sub` 的 logout_token，Echo 终止本地会话

#### Scenario: 登出携带 sid

- **WHEN** 用户在浏览器登出 Hive
- **THEN** 通知含当前会话 `sid`，RP 只终止该会话

#### Scenario: 非法 URI 不投递

- **WHEN** client 未配置 URI 或 URI 非 HTTPS
- **THEN** 不发起投递，主流程不受影响

### Requirement: chat-web 公共客户端接入

Hive SHALL 通过迁移种子/迁移提供公共 OIDC 客户端 `chat-web`（`name=FDE2E Chat`、`kind=public`、`require_pkce=true`、`realm_scope=both`、scopes `openid profile`、redirect 精确匹配 `https://chat.fde2e.com/`、`https://alpha-chat.fde2e.com/`、`http://localhost:8090/`、`http://127.0.0.1:8090/`），其 issuer 随统一登录中心切换为 `https://account.fde2e.com`；internal 员工与 external 客户均可在 accounts 域授权 `chat-web`，external 客户还须满足 Chat 应用发布状态（`public_on` 或 `beta` 名单内）才可完成 Chat 登录。

#### Scenario: chat-web 授权码 + PKCE 兑换
- GIVEN `chat-web` 公共客户端已 seed 且 issuer 为 accounts，浏览器以 PKCE S256 发起 authorize 并同意
- WHEN 从 `https://chat.fde2e.com` 跨域 `POST /oauth/token`（authorization_code + code + code_verifier）
- THEN 返回 access_token；响应带该来源 ACAO；OPTIONS 预检 204 带允许头；external 客户在 Chat 为 public_off 时 authorize/exchange 被拒

### Requirement: chat-web 的 CORS 与 PKCE 兑换

`/oauth/token` 与 discovery（及 userinfo/revoke）MUST 对 `CHAT_CLIENT_ORIGINS` 白名单来源返回 CORS 头并响应 `OPTIONS` 预检；CSRF `originGuard` MUST 对 `/oauth/*` 的 POST 放行 chat origins。`/oauth/token` MUST 接受 `chat-web` 的 PKCE S256 授权码兑换（无 client secret），并校验 client `realm_scope` 与账号 realm 匹配、token `issuer` 等于 accounts issuer 及账号 active 非 banned。

#### Scenario: 非白名单来源无 CORS 授权
- GIVEN 来源不在 `CHAT_CLIENT_ORIGINS`
- WHEN 跨域请求 `/oauth/token` 或 `/.well-known/openid-configuration`
- THEN 响应不包含 `Access-Control-Allow-Origin`
