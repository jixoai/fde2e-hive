# token-browser-login Specification (delta: fix-agent-attachment-hardening)

## MODIFIED Requirements

### Requirement: 令牌快速登录入口与 URL 安全

两入口 SPA SHALL 在渲染受保护页与发出任何 API 请求之前读取 `?token=` 或 `#token=`；令牌 MUST 只出现在 `POST /api/auth/token/exchange` 的请求 body 中，MUST NOT 进入任何其他请求 URL、查询串、日志、审计、Referer 或 localStorage/sessionStorage；读取后 MUST 立即以 `history.replaceState` 剥离 `token` 参数（保留其余 path/query/hash）。兑换落地页 MUST 覆盖加载/成功/错误/权限不足五态，错误文案可读（失效/过期/无权限/网络），不得回显令牌；成功进入目标页后 MUST 在壳层显示「令牌登录」身份标识并以该 AI 员工身份退出。nginx 所有 vhost（含 `listen 80;` 重定向块）访问日志 MUST 不记录查询串与 Referer（`log_format` 只用 `$uri`，裸 `$request_uri`/`$args`/`$query_string` 不得进日志格式），页面响应 MUST 设置 `Referrer-Policy: no-referrer` 或等效防泄漏。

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

#### Scenario: 所有 vhost（含 80 口重定向块）日志不含 query 与 Referer

- **WHEN** 带 `?token=`（任意大小写或百分号编码，如 `toke%6e=`、`tok%65n=`）的请求命中 account/hive/旧域 vhost 的 443 或 `listen 80;` 重定向 server 块
- **THEN** 访问日志仅记 `$request_method $uri $server_protocol` 与 `"-"` 占位 Referer，不含任何查询串；80 块显式使用同一无 query safe 格式，不继承 http 级 `main`；重定向 Location 可保留原 query（不落日志）
