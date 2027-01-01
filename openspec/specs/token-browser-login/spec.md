# token-browser-login Specification

## Purpose
URL 令牌登录：AI 员工的 API 令牌（含挂靠令牌）常留 URL（`?token=`/`#token=`）作为当前标签页的每请求凭证，覆盖 `account.fde2e.com?token=…`、`hive.fde2e.com?token=…` 与 `/mail?token=…`；令牌不写 DB、不建会话、不签 Cookie，同浏览器可同时打开多个 AI 员工链接，并保证令牌不落日志/Referer、受众不串、作用域不放大。

## Requirements

### Requirement: 令牌兑换会话端点与受众

系统 SHALL 提供匿名 `POST /api/auth/token/exchange`（JSON body `{token}`，no-store，限流）：仅接受有效、未吊销、未过期且属主为 internal active `actor_kind=agent` 的 `api_tokens`；成功 MUST 签发 host-only 会话，受众由请求 Host 决定（`account.fde2e.com`→accounts，`hive.fde2e.com`→hive），MUST NOT 跨受众，到期 MUST 不晚于令牌 `expires_at`，并记录 `sessions.origin_token_id`。令牌会话 MUST NOT 写多账户挂载列表、MUST NOT 走 `/authorize` 授权确认、每次请求 MUST 复查令牌有效性，按令牌 scopes 逐请求封顶（不得因登录提权），并豁免 `mustChangePassword` 门。成功写 `token.login` 审计，失败写 `token.login.fail` 并统一 401。

#### Scenario: 以 AI 员工令牌登录 hive

- **WHEN** 用户带 `hive.fde2e.com/mail?token=<apple 的挂靠令牌>` 打开页面，SPA 立即剥离 URL 并 `POST /api/auth/token/exchange {token}`
- **THEN** 返回 200 并 Set-Cookie host-only hive 会话；该会话可打开 Webmail、按 `mail.basic` 读取 Apple 自己的邮箱；写 `token.login` 审计（含 accountId/tokenId/audience=hive/host）

#### Scenario: 受众与账号资格校验

- **WHEN** 在 account 域用同一令牌兑换，或令牌属主为 human/external/banned/非 active 账号
- **THEN** 受众按请求 Host 落库（accounts 或 hive），不互相转换；human/external/banned/非 active 令牌一律 401 `E_INVALID_CREDENTIALS` 并写 `token.login.fail`（reason 可读），不建立会话

#### Scenario: 吊销/轮换/过期即时失效

- **WHEN** 令牌由令牌会话建立后被吊销、轮换或过期
- **THEN** 该令牌会话下一次请求返回 401（不再依赖过期时间），SSE/WS 在既有复查周期内关闭

#### Scenario: 作用域封顶不提权

- **WHEN** 令牌仅含 `mail:read` 的令牌会话请求 `POST /api/mail/webmail/send` 或 `/api/admin/*`
- **THEN** 返回 403（无 `mail:send` scope / 非 admin），即使浏览器会话路径本来允许也不能借会话绕过令牌 scope；`/api/admin/*` 仍要求 internal human admin

#### Scenario: 强改密账号的令牌登录

- **WHEN** 属主 AI 员工 `mustChangePassword=true` 仍持有有效令牌
- **THEN** 令牌兑换成功建立会话且不被首登强改密门拦截；`/api/auth/me` 回显 `tokenLogin=true`，壳层显示「令牌登录」

### Requirement: 令牌快速登录入口与 URL 安全

两入口 SPA SHALL 在渲染受保护页与发出任何 API 请求前读取 `?token=`/`#token=`，并以 `history.replaceState` 剥离 `token`；令牌 MUST 只出现在 `POST /api/auth/token/exchange` 的 body，MUST NOT 进入其他 URL、查询串、日志、审计、Referer 或浏览器存储。落地页 MUST 覆盖加载/成功/错误/权限不足五态，文案可读且不回显令牌；成功后壳层 MUST 显示「令牌登录」标识并以该 AI 员工身份退出。账号与 Hive vhost（account.fde2e.com、hive.fde2e.com、旧域 accounts.fde2e.com 的 80/443 块）访问日志 MUST 不记查询串与 Referer（`log_format` 只用 `$uri`；裸 `$request_uri`/`$args`/`$query_string` 不入日志），页面 MUST 设 `Referrer-Policy: no-referrer` 或等效防泄漏。

#### Scenario: query 令牌被立即剥离

- **WHEN** 用户打开 `account.fde2e.com?token=abc` 或 `hive.fde2e.com/mail?token=abc`
- **THEN** 首屏在任何 `fetch` 之前 `replaceState` 去掉 `token`；令牌仅出现在随后 POST body；页面刷新/后续导航 URL 无 token；访问日志不含 token 明文

#### Scenario: 由 URL 生成的快速登录链接

- **WHEN** 管理员在挂靠 UI 复制快速登录链接
- **THEN** 生成 `https://hive.fde2e.com/?token=<令牌>`、`https://account.fde2e.com/?token=<令牌>`、`https://hive.fde2e.com/mail?token=<令牌>`（实现也可使用 `#token=`，规格允许；但服务端/日志不得记录），打开后按「令牌兑换会话端点与受众」建立会话

#### Scenario: 失效令牌的错误态

- **WHEN** 用户打开带已吊销/已过期/伪造令牌的链接
- **THEN** 落地页显示可读错误「登录链接已失效或已过期」并提供重新登录入口（跳 accounts 登录），不建立会话、不回显令牌

#### Scenario: 落地后身份与退出

- **WHEN** 令牌兑换成功后进入 hive 或 accounts
- **THEN** 壳层显示「令牌登录」标识（账号名/显示名）；点击退出只清除该 host 会话并回登录页；不产生多账户挂载条目

#### Scenario: 账号与 Hive vhost（含 80 口重定向块）日志不含 query 与 Referer

- **WHEN** 带 `?token=`（任意大小写或百分号编码，如 `toke%6e=`、`tok%65n=`）的请求命中 account.fde2e.com / hive.fde2e.com / 旧域 accounts.fde2e.com vhost 的 443 或 `listen 80;` 重定向 server 块
- **THEN** 访问日志仅记 `$request_method $uri $server_protocol` 与 `"-"` 占位 Referer，不含任何查询串；80 块显式使用同一无 query safe 格式，不继承 http 级 `main`；重定向 Location 可保留原 query（不落日志）

### Requirement: 令牌登录访问 Webmail 与工作邮箱

以 AI 员工令牌建立的会话 SHALL 可打开 hive 域 Webmail（`/mail`）并解析为该 AI 员工自己的邮箱（BFF 按会话账号 `Resolve(accountID)`，MUST NOT 要求或接受客户端传入 `mailboxId`/`accountId` 冒充他人）；可读取 `GET /api/mail/me` 设置信息并按 `mail.basic` 能力与令牌 `mail:read` scope 生效；写操作/发信 MUST 按 `mail:write`/`mail:send` scope 与能力门判断，无 scope 返回 403 可读文案。管理员代读 `?mailbox=<id>` 的既有规则 MUST 保持不变，且令牌会话 MUST NOT 获得代读能力。

#### Scenario: 令牌登录打开 AI 员工邮箱

- **WHEN** 以 Apple AI 员工的挂靠令牌（含 `mail:read`、`mail:write`）登录 `hive.fde2e.com/mail?token=…`
- **THEN** Webmail 显示 Apple 自己地址的收件箱，可读信与附件；不需要管理员身份，不出现代读横幅或 `mailboxId` 参数

#### Scenario: 窄作用域令牌被拒写操作

- **WHEN** 仅含 `mail:read` 的令牌会话尝试发信、保存草稿或修改邮箱设置
- **THEN** 返回 403（缺少 `mail:send`/`mail:write` 或 `mail.basic` 不满足），UI 显示权限不足且不发送请求数据

#### Scenario: 令牌会话不可代读他人邮箱

- **WHEN** 令牌会话在 URL 携带 `?mailbox=<其他邮箱 id>` 或调用 Webmail 时带 `accountId`
- **THEN** 返回 403/400 可读错误，不读取目标邮箱
