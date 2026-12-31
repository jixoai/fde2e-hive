# oidc-provider Specification (delta: feat-accounts-consent-ux)

## MODIFIED Requirements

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
