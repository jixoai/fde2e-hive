# api-tokens Specification

## Purpose
定义 API 令牌的生命周期、存储与展示安全、Bearer 鉴权授权和控制台管理，确保机器凭据
按最小权限签发、可审计、可吊销，并在窄屏与桌面都保持可操作。

## Requirements

### Requirement: API 令牌生命周期

系统 SHALL 提供 `GET /api/tokens`（列表）、`POST /api/tokens`（创建）、
`DELETE /api/tokens/:id`（吊销）。令牌 SHALL 具备：可读名称（用途）、作用域（能力集合）、
可选过期时间、创建时间与最近使用时间；创建响应 SHALL **仅一次**返回明文令牌，
其后任何读取 MUST NOT 回显明文（只回显前缀）。全部令牌动作 SHALL 落审计。

#### Scenario: 创建只回显一次明文

- **WHEN** 用户创建令牌
- **THEN** 创建响应含明文令牌与可辨识前缀，且明确「仅显示一次」；再次 `GET /api/tokens`
  仅返回前缀与元数据，不含明文

#### Scenario: 吊销即时生效

- **WHEN** 用户吊销某令牌后以该令牌发起 API 请求
- **THEN** 请求返回 401，令牌状态变为 `revoked`，且产生审计事件

#### Scenario: 过期令牌拒绝

- **WHEN** 使用已过 `expiresAt` 的令牌发起请求
- **THEN** 返回 401，状态为 `expired`

### Requirement: 令牌存储与展示安全

令牌凭证 MUST 仅以哈希形式持久化（MUST NOT 存储明文）；明文 MUST 仅在创建响应出现。
列表与详情响应 MUST NOT 含明文。令牌 SHALL 具可辨识前缀以便肉眼区分（呼应 Cloudflare
令牌前缀惯例）。

#### Scenario: 数据库无明文

- **WHEN** 检查令牌存储
- **THEN** 无明文字段，仅有哈希与元数据

#### Scenario: 列表只回显前缀

- **WHEN** 请求 `GET /api/tokens`
- **THEN** 每项含前缀（如 `hvt_abc…`）与名称/作用域/时间，不含完整凭证

### Requirement: 令牌鉴权与授权

系统 SHALL 接受 `Authorization: Bearer <token>` 作为 cookie 会话的替代鉴权，用于 API 请求；
令牌的授权范围 MUST 不超过签发账户的当前有效能力（`can(capability)` 语义），
且 MUST 受与被禁用账户一致的封禁/限流约束。前端 MUST NOT 参与授权判定。
令牌快速登录建立的浏览器会话 MUST 同样按令牌 scopes 逐请求封顶（`HasScope` 对令牌会话生效），
不得因取得会话而放大作用域；挂靠令牌（`issued_via=attachment`）MUST 不出现在属主自服务
`GET /api/tokens` 列表与 `DELETE /api/tokens/:id` 吊销面，只经挂靠接口管理。

#### Scenario: Bearer 鉴权等价会话

- **WHEN** 以有效 Bearer 令牌请求受保护 API
- **THEN** 请求被接受，权限按签发账户的**当前**能力判定（能力被回收后令牌同步失效于该能力）

#### Scenario: 账户禁用令牌失效

- **WHEN** 签发账户被禁用后使用其令牌
- **THEN** 请求被拒（401/403），不因令牌仍存续而绕过封禁

#### Scenario: 令牌会话作用域封顶

- **WHEN** 以仅含 `mail:read` 的令牌快速登录后，以该浏览器会话请求 `POST /api/mail/webmail/send` 或 `/api/admin/*`
- **THEN** 按令牌 scopes 返回 403（无 `mail:send` / 无管理权限），作用域不因会话建立而放大；以无 scope 限制的浏览器登录会话访问同样接口不受本封顶影响

#### Scenario: 挂靠令牌不出现在自服务令牌面

- **WHEN** 属主 AI 员工或任何账号调用 `GET /api/tokens` 或 `DELETE /api/tokens/{挂靠令牌 id}`
- **THEN** 列表不包含 attachment 来源令牌；吊销返回 404（只能经挂靠接口撤销）

### Requirement: API 令牌页面

控制台 SHALL 提供 `/tokens` 页面：表格（名称/前缀/作用域/创建/最近使用/到期/操作）+ 状态筛选
+ 搜索；创建对话框（名称 + 能力作用域 + 过期）后展示**一次性明文**（含复制与「仅显示一次」
警示）；吊销 MUST 走 type-to-confirm（键入令牌名）。页面 MUST 覆盖加载/空/错误/权限不足四态。

#### Scenario: 空态引导

- **WHEN** 当前作用域无令牌
- **THEN** 呈现空态「还没有 API 令牌」+「令牌用于脚本/CI 免登录调用 Hive API」+「创建令牌」

#### Scenario: 吊销需键入令牌名

- **WHEN** 用户对某令牌点击「吊销令牌」
- **THEN** 确认对话框要求键入该令牌名称方可启用确认键

### Requirement: 令牌签发来源标记与 console-only 操作豁免

`api_tokens` SHALL 持久化签发来源 `issued_via ∈ {self_service, cli, attachment}`：
自服务通道为 `self_service`；CLI 浏览器授权（`POST /api/cli/token` 换票腿）为 `cli`；
AI 员工挂靠签发者为 `attachment`（带 `attachment_id`）。签发来源 MUST NOT 出现在任何响应体中。
挂靠令牌与 `self_service` 同等：仅可访问属主账号 scope 允许的自助资源，
MUST NOT 进入 `requireAdminConsole` 保护的全局策略操作，也不享受 admin `cli` 令牌豁免。
`requireAdminConsole` 保护的全局策略操作（邀请注册/settings）SHALL 接受浏览器管理员会话
或 **admin 角色账户的 `cli` 来源令牌**；`self_service`、`attachment` 与非 admin 账户的令牌 MUST 拒绝。

#### Scenario: 自服务 PAT 仍被拒绝

- **WHEN** 以 `POST /api/tokens` 创建的令牌（self_service）请求 `GET /api/admin/invite-registrations`
- **THEN** 返回 403（`E_FORBIDDEN`，提示「管理员操作不支持 API 令牌」），不产生任何变更

#### Scenario: admin 的 CLI 令牌可执行 console 操作

- **WHEN** 管理员经浏览器批准 `hive auth login` 取得 CLI 令牌后请求
  `GET /api/admin/invite-registrations` 或 `PUT /api/admin/settings/auth`
- **THEN** 请求被接受（等价浏览器管理员会话），并按既有规则写入审计

#### Scenario: 非 admin 的 CLI 令牌仍被角色拦截

- **WHEN** 非 admin 账户的 CLI 令牌请求 `GET /api/admin/invite-registrations`
- **THEN** 返回 403（角色不足），与浏览器会话路径一致

#### Scenario: 来源标记不影响令牌生命周期

- **WHEN** 检查令牌列表/吊销/过期行为
- **THEN** 与既有规格完全一致；`issued_via` 不出现在任何响应

#### Scenario: 挂靠令牌不能执行 console 操作

- **WHEN** 以 `issued_via=attachment` 的令牌请求 `/api/admin/*` 控制台操作
- **THEN** 返回 403（非 admin/无豁免），不产生变更；即使其属主是 admin 角色 AI 员工亦按角色与来源双重拒绝

#### Scenario: 挂靠令牌作用域封顶且不可铸造新令牌

- **WHEN** 以挂靠令牌或其令牌登录会话请求控制台全局策略操作、`POST /api/tokens`
- **THEN** 分别返回 403「管理员操作不支持 API 令牌」「挂靠令牌不能创建新的 API 令牌」；挂靠令牌仅可访问属主自 service 资源与 scope 允许的自助资源

### Requirement: 令牌作用域选择器可操作

创建令牌对话框中的作用域选择器 SHALL 在 390×844 与 1440×900 视口下提供非零高度、
可滚动的分组列表；MUST NOT 因标题、搜索或角色预设占用全部高度而出现零高度列表。
全部已注册 scope（含 `mail:read` / `mail:write` / `mail:send` / `mail:admin`）MUST
可通过滚动触达并勾选，页面 MUST NOT 出现横向溢出。

#### Scenario: 窄屏选择邮件 scope

- **WHEN** 用户在 390×844 视口打开 `/tokens` 的创建令牌对话框并滚动作用域列表
- **THEN** 列表视口高度大于 0，邮件分组可见，能够勾选 `mail:read`/`mail:write`/`mail:send`，
  且对话框与页面均无横向溢出

#### Scenario: 桌面两栏不被破坏

- **WHEN** 用户在 1440×900 视口打开同一对话框
- **THEN** 表单与作用域选择器保持两栏布局，列表视口高度不小于 260px，可滚动到全部 scope
