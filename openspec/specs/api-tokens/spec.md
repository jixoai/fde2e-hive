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
URL 令牌身份（`X-Hive-Token` 头或 GET/HEAD 的 `token` 查询）MUST 同样按令牌 scopes 逐请求封顶（`HasScope` 生效），
不得因取得身份而放大作用域；挂靠令牌（`issued_via=attachment`）MUST 不出现在属主自服务
`GET /api/tokens` 列表与 `DELETE /api/tokens/:id` 吊销面，只经挂靠接口管理。

#### Scenario: Bearer 鉴权等价会话

- **WHEN** 以有效 Bearer 令牌请求受保护 API
- **THEN** 请求被接受，权限按签发账户的**当前**能力判定（能力被回收后令牌同步失效于该能力）

#### Scenario: 账户禁用令牌失效

- **WHEN** 签发账户被禁用后使用其令牌
- **THEN** 请求被拒（401/403），不因令牌仍存续而绕过封禁

#### Scenario: URL 令牌身份作用域封顶

- **WHEN** 以仅含 `mail:read` 的 URL 令牌身份请求 `POST /api/mail/webmail/send` 或 `/api/admin/*`
- **THEN** 按令牌 scopes 返回 403（无 `mail:send` / 无管理权限），作用域不因取得身份而放大；以无 scope 限制的浏览器登录会话访问同样接口不受本封顶影响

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
或 **admin 角色账户的 `cli` 来源令牌**；`self_service`、`attachment`、URL 令牌身份与非 admin 账户的令牌 MUST 拒绝。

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

- **WHEN** 以挂靠令牌或其 URL 令牌身份请求控制台全局策略操作、`POST /api/tokens`
- **THEN** 分别返回 403「管理员操作不支持 API 令牌」「挂靠令牌不能创建新的 API 令牌」/「令牌登录身份不能创建新的 API 令牌」；挂靠令牌仅可访问属主自 service 资源与 scope 允许的自助资源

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

### Requirement: 创建令牌对话框的 Steps 步骤语义

`/tokens` 的创建访问令牌对话框 SHALL 使用共享 `Steps`（`variant="dialog"`）：固定 `DialogTitle`「创建访问令牌」、
`DialogDescription` 为 `sr-only`，MUST NOT 出现「创建 API 令牌」「创建含写权限的令牌？」或手写步数文案。步骤 MUST 由当前
作用域动态推导：仅只读作用域时为 1 步 `fill`「填写令牌信息」，页脚直接「创建令牌」（只读令牌不打断流程）；含任一写作用域时
为 2 步 `fill` → `confirm`「确认写权限范围」。步骤条 MUST 以 `ol`/`li` 呈现并带 `aria-current="step"` 与
`done`/`current`/`upcoming`，当前步内容由该步标题命名；已完成步 SHALL 可回跳且保留草稿，提交在途 MUST 禁回跳。

#### Scenario: 只读单步不打断流程

- **WHEN** 打开创建访问令牌对话框并保持默认只读作用域
- **THEN** 步骤条只有 1 步「填写令牌信息」（`aria-current="step"`，无确认步、无进度条/手写步数文案），页脚为「取消 / 创建令牌」；点击「创建令牌」直接 `POST /api/tokens` 并进入一次性明文对话框，不出现确认步

#### Scenario: 选择写作用域变为两步并可回跳保留草稿

- **WHEN** 在填写步应用「部署」预设（含 `tunnels:write`）或勾选任一写作用域，再点击「下一步：确认写权限」
- **THEN** 步骤条由 1 步变为「填写令牌信息」「确认写权限范围」2 步，`confirm` 步 `aria-current="step"`、`fill` 步 `done`；点击已完成步 `fill` 或「上一步」回到填写步且名称/过期天数/作用域草稿保留、`aria-current="step"` 只落在当前步

#### Scenario: 提交在途禁回跳

- **WHEN** 在确认步点击「仍要创建」且创建请求仍在途
- **THEN** 已完成步 `fill` 触发器降级为不可点击标签，「上一步」与「仍要创建」禁用，请求完成后一次性明文对话框出现

### Requirement: 创建令牌的校验、提交与一次性明文

填写步 SHALL 校验名称非空且 ≤64 字符、过期天数为 1–90 整数；失败 MUST 驻留 `fill` 步、就地 `FieldError`、不切换步骤且不发
`POST /api/tokens`。确认步 MUST 展示危险 `Alert` 与令牌名/作用域数/写权限数/过期天数摘要；「仍要创建」MUST 发送既有
`{name, scopes, expiresInDays}`（`scopes` 原样提交）；成功后一次性明文与校验流程 MUST 保持既有语义，关闭后不可再取。

#### Scenario: 校验拦截不前进不提交

- **WHEN** 名称为空或过期天数非法时在只读单步点「创建令牌」，或含写权限时点「下一步：确认写权限」
- **THEN** 不切换步骤、不发 `POST /api/tokens`，当前步就地显示名称/过期天数错误并聚焦名称输入

#### Scenario: 写权限确认步摘要与 payload 精确

- **WHEN** 填写名称「部署令牌」、应用「部署」预设（3 项作用域含 1 项写权限）、进入确认步并点击「仍要创建」
- **THEN** 确认步展示「写权限会改变你的资源」危险警示与含令牌名/作用域数/写权限数/天数摘要；请求体精确为 `{"name":"部署令牌","scopes":["account:read","tunnels:read","tunnels:write"],"expiresInDays":30}`，随后一次性明文对话框展示明文、复制与「仅显示一次」

#### Scenario: 创建失败退回填写步

- **WHEN** 创建请求返回错误
- **THEN** 就地显示「创建失败」`Alert` 与错误信息并退回 `fill` 步，草稿与选择保留，可修改后重试

### Requirement: 创建令牌对话框的取消重置与布局

取消或关闭对话框后重新打开 MUST 重置到 `fill` 步、默认只读作用域、空名称与 30 天，且无残留错误。窄屏（<md）MUST 无横向溢出、
内容区由 `Steps` 独立滚动、页脚按钮与步骤触发器触控高度 ≥44px；1440×900 MUST 保持表单与作用域选择器两栏且选择器列表视口
高度 ≥260px；选择器内置保存动作 MUST 由 `hideSave` 隐藏并由页脚承接。

#### Scenario: 取消后重新打开重置

- **WHEN** 选择写作用域、进入确认步或触发错误后取消/关闭对话框，再重新打开
- **THEN** 回到 `fill` 单步（默认只读 1 步）、名称为空、作用域恢复默认 12 项、过期 30 天、无错误提示

#### Scenario: 390 窄屏与 1440 桌面两栏

- **WHEN** 在 390×844 与 1440×900 打开创建对话框
- **THEN** 390 下页面与对话框无横向溢出、内容区独立滚动、页脚按钮与已完成步骤触发器 ≥44px；1440 下表单与选择器保持两栏且选择器列表滚动视口高度 ≥260px
