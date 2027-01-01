# token-browser-login Specification (delta: feat-token-in-url-auth)

## REMOVED Requirements

### Requirement: 令牌兑换会话端点与受众

**Reason**: 旧契约 `POST /api/auth/token/exchange` 把令牌写入 DB（sessions 行 + origin_token_id）并签 host-only Cookie；Owner 明确令牌必须常留 URL、不写 DB、同浏览器多 AI 员工链接并行不冲突。
**Migration**: 删除端点与 `sessions.origin_token_id`（迁移 0062，Alpha 零兼容）；由匿名 `GET /api/auth/token/validate` 校验端点与每请求 URL 令牌鉴权替代。

### Requirement: 令牌快速登录入口与 URL 安全

**Reason**: 旧契约要求 SPA 首屏剥离 `?token=` 并经 exchange 换取会话；新设计令牌保留在地址栏作为标签页凭证，不剥离、不落库、不签 Cookie。
**Migration**: 无需客户端迁移；旧 `?token=` 链接形态继续可用，只是地址栏保留令牌、不再建立 DB/Cookie 会话。

### Requirement: 令牌登录访问 Webmail 与工作邮箱

**Reason**: 旧契约按令牌会话描述 Webmail 访问与管理员代读拒绝；新的 URL 令牌身份需保留同等 scope/受众/拒绝边界，并追加 HTML 同源 URL 令牌重写与 SSE 按令牌复查。
**Migration**: 语义等价替换为「URL 令牌访问 Webmail 与工作邮箱」，既有测试与前端通道同步更新。

## ADDED Requirements

### Requirement: URL 令牌常驻凭证与校验端点

系统 SHALL 以带 `token` 的链接作为 AI 员工免密登录凭证：令牌 MUST 常留 URL（`?token=`/`#token=`），MUST NOT 写 DB（无 sessions 行、无 origin_token_id 列）、MUST NOT 签 Cookie 或写多账户挂载。匿名 `GET /api/auth/token/validate`（no-store、按 IP 与令牌前缀限流、仅读 `X-Hive-Token` 头）校验令牌存在、未吊销、未过期、挂靠有效且属主为 internal active `actor_kind=agent`；成功返回 `{account, mustChangePassword:false, tokenLogin:true, audience}` 并写 `token.login` 审计，失败统一 401 `E_INVALID_CREDENTIALS` 并写 `token.login.fail`。

#### Scenario: 以 AI 员工令牌打开自称链接

- **WHEN** 用户带 `hive.fde2e.com/mail?token=<apple 的挂靠令牌>` 打开页面
- **THEN** 地址栏保留 `?token=`，SPA 以 `X-Hive-Token` 头调用 `GET /api/auth/token/validate`；返回 200 且无 Set-Cookie、sessions 表无新行；响应含 `tokenLogin:true`、`audience=hive`；写 `token.login` 审计（accountId/tokenId/audience/host/issuedVia/tokenPrefix）

#### Scenario: 受众与账号资格校验

- **WHEN** 同一令牌在 account 域与 hive 域分别请求校验端点，或令牌属主为 human/external/banned/非 active 账号
- **THEN** 受众按请求 Host 返回（`account.fde2e.com`→accounts，`hive.fde2e.com`→hive），不互相转换；human/external/banned/非 active 令牌一律 401 `E_INVALID_CREDENTIALS` 并写 `token.login.fail`（reason 可读），不建立任何会话或 Cookie

#### Scenario: 吊销/轮换/过期即时失效

- **WHEN** 令牌在页面打开后被吊销、轮换或过期
- **THEN** 下一次 API 请求或 SSE 复查返回/关闭（401 `E_INVALID_CREDENTIALS`），不依赖先前校验结果，也不依赖会话过期时间

#### Scenario: 作用域封顶不提权

- **WHEN** 仅含 `mail:read` 的 URL 令牌身份请求 `POST /api/mail/webmail/send` 或 `/api/admin/*`
- **THEN** 返回 403（无 `mail:send` scope / 非 admin），即使浏览器会话路径本来允许也不能借身份绕过令牌 scope；`/api/admin/*` 仍要求 internal human admin

#### Scenario: 强改密账号的令牌登录

- **WHEN** 属主 AI 员工 `mustChangePassword=true` 仍持有有效令牌
- **THEN** URL 令牌身份不被首登强改密门拦截；`/api/auth/me` 回显 `tokenLogin=true`，壳层显示「令牌登录」

### Requirement: URL 令牌每请求鉴权与作用域

受保护/可选 `/api/*` 请求 SHALL 先解析 URL 令牌：读 `X-Hive-Token` 头；缺席且方法为 GET/HEAD 时可读查询参数 `token`（供图片、SSE、附件下载等）。非 GET/HEAD 查询 `token` MUST NOT 鉴权。`X-Hive-Token` 优先于 Cookie；显式携带但无效的 URL 令牌 MUST 失败关闭 401，MUST NOT 回落 Cookie。令牌身份 `TokenSession()=true`，按令牌 scopes 逐请求封顶、豁免强改密门、`/api/admin/*` 403，且 MUST NOT 铸造新令牌、改密/重置密码、走 CLI 或代读他人邮箱。

#### Scenario: 同一浏览器多令牌并行

- **WHEN** 同一浏览器（同 Cookie 域）同时打开 AI 员工 A 与 B 的带 token 链接，且浏览器另有属主 Cookie 会话
- **THEN** A 标签页带 `X-Hive-Token: <A令牌>` 的请求解析为 A，B 标签页解析为 B，互不覆盖；令牌请求优先于属主 Cookie，`/api/auth/me` 分别回显 A/B 身份且 `tokenLogin=true`

#### Scenario: 查询令牌仅限 GET/HEAD

- **WHEN** 客户端以 `?token=<有效令牌>` 发起 GET 头像/附件/SSE 请求，或对 POST/DELETE 端点携带查询参数 `token`（不带头）
- **THEN** GET/HEAD 解析为令牌身份并成功；POST/DELETE 查询令牌不参与鉴权（无有效 Cookie 时 401，有 Cookie 时按 Cookie 身份，不按令牌身份）

#### Scenario: 无效令牌失败关闭

- **WHEN** 请求携带 `X-Hive-Token` 或 GET 查询 `token` 但令牌已吊销/轮换/过期/挂靠失效/不存在，同时浏览器带有有效属主 Cookie
- **THEN** 返回 401 `E_INVALID_CREDENTIALS`「登录链接已失效或已过期」，不回落 Cookie 身份、不建会话

#### Scenario: 既有拒绝保持不变

- **WHEN** 令牌身份请求 `POST /api/tokens`、CLI 授权交换、附件变更、密码修改/重置、`/api/admin/*`、或带 `?mailbox=<他人>` 调 Webmail
- **THEN** 均返回 403/401 可读拒绝，不因身份路径变化而放宽；`POST /api/auth/logout` 对令牌身份不删任何 sessions 行、不发 Set-Cookie、不影响同浏览器属主 Cookie 会话

### Requirement: 令牌登录入口与 URL 保留

两入口 SPA SHALL 首屏同步读取 `?token=`/`#token=` 并仅存于当前标签页内存（MUST NOT 写 localStorage/sessionStorage/cookie/history state），MUST NOT 剥离地址栏令牌、MUST NOT 调用已删除的 exchange；改以 `X-Hive-Token` 头 `GET /api/auth/token/validate`。校验通过后 SPA 内部导航/重定向 MUST 保持地址栏带 `?token=`（保留其它 query/hash）；无法设头的同源通道（头像、Webmail 附件/SSE、支付/联系 SSE）MUST 以 query `token` 携带。落地页覆盖加载/错误/限流/权限不足态且不回显令牌；令牌模式退出只清本标签令牌并整页回登录页。vhost 日志不记 query 与 Referer，页面设 `Referrer-Policy: no-referrer`。

#### Scenario: query 令牌保留在地址栏

- **WHEN** 用户打开 `account.fde2e.com?token=abc` 或 `hive.fde2e.com/mail?token=abc` 并完成校验、在 SPA 内导航或刷新
- **THEN** 首屏任何 `fetch` 之前地址栏仍为 `?token=abc`；校验请求为 GET，令牌只在 `X-Hive-Token` 头（不出现于请求 URL/查询/body）；SPA 内导航后地址栏仍保留 `?token=abc`（其它 query/hash 保留），刷新后再次校验并进入；localStorage/sessionStorage 为空；访问日志不含令牌明文

#### Scenario: 由 URL 生成的快速登录链接

- **WHEN** 管理员在挂靠 UI 复制快速登录链接
- **THEN** 生成 `https://hive.fde2e.com/?token=<令牌>`、`https://account.fde2e.com/?token=<令牌>`、`https://hive.fde2e.com/mail?token=<令牌>`（实现也可使用 `#token=`，规格允许；但服务端/日志不得记录），打开后按校验端点校验身份并在后续请求携带 `X-Hive-Token`

#### Scenario: 失效令牌的错误态

- **WHEN** 用户打开带已吊销/已过期/伪造令牌的链接
- **THEN** 落地页显示可读错误「登录链接已失效或已过期」并提供「重新登录」入口（清本标签令牌并跳 accounts 登录，不带 token），不回显令牌

#### Scenario: 落地后身份与退出

- **WHEN** 令牌校验成功后进入 hive 或 accounts
- **THEN** 壳层显示「令牌登录」标识（账号名/显示名）；点击退出只清本标签令牌并回登录页，不删除属主 Cookie 会话、不写多账户挂载条目

#### Scenario: 账号与 Hive vhost（含 80 口重定向块）日志不含 query 与 Referer

- **WHEN** 带 `?token=`（任意大小写或百分号编码，如 `toke%6e=`、`tok%65n=`）的请求命中 account.fde2e.com / hive.fde2e.com / 旧域 accounts.fde2e.com vhost 的 443 或 `listen 80;` 重定向 server 块
- **THEN** 访问日志仅记 `$request_method $uri $server_protocol` 与 `"-"` 占位 Referer，不含任何查询串；80 块显式使用同一无 query safe 格式，不继承 http 级 `main`；重定向 Location 可保留原 query（不落日志）

### Requirement: URL 令牌访问 Webmail 与工作邮箱

URL 令牌身份 SHALL 打开 hive 域 Webmail（`/mail`）并解析为其 AI 员工自己的邮箱（BFF 按身份账号 `Resolve(accountID)`，拒绝客户端 `mailboxId`/`accountId` 冒充）；读/写/发信按 `mail:read`/`mail:write`/`mail:send` scope 与能力门判断。邮件详情 MUST `no-store`，同源图片/附件 URL 在 URL 令牌请求下 MUST 追加 `token` 查询（可与 `mailboxId` 叠加）；SSE 流 MUST 对令牌身份按 URL 令牌周期复查并在失效后关闭。管理员代读 `?mailbox=` 规则不变，令牌身份 MUST NOT 获得代读能力。

#### Scenario: 令牌登录打开 AI 员工邮箱

- **WHEN** 以 Apple AI 员工挂靠令牌（含 `mail:read`、`mail:write`）打开 `hive.fde2e.com/mail?token=…`
- **THEN** Webmail 显示 Apple 自己地址的收件箱，可读信与附件；详情的同源图片/附件 URL 带 `token` 查询，`GET /api/mail/webmail/attachments?...&token=` 与 `images?...&token=` 成功；不出现代读横幅

#### Scenario: 窄作用域令牌被拒写操作

- **WHEN** 仅含 `mail:read` 的 URL 令牌身份尝试发信、保存草稿或修改邮箱设置
- **THEN** 返回 403（缺少 `mail:send`/`mail:write`），UI 显示权限不足且不发送请求数据

#### Scenario: 令牌身份不可代读他人邮箱

- **WHEN** URL 令牌身份在 URL 携带 `?mailbox=<其他邮箱 id>` 或带 `accountId` 调用 Webmail
- **THEN** 返回 403/400 可读错误，不读取目标邮箱

#### Scenario: SSE 事件流按令牌复查

- **WHEN** URL 令牌身份打开 Webmail SSE，其后令牌被吊销、轮换、过期或挂靠失效
- **THEN** 30 秒复查周期内连接关闭（按 URL 令牌重校验，不查会话表，不因无会话行而立即断开）
