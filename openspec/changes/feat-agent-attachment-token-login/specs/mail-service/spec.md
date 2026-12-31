# mail-service Specification (delta: feat-agent-attachment-token-login)

## MODIFIED Requirements

### Requirement: 自助邮箱设置

系统 SHALL 提供 `GET /api/mail/me` 与 `POST /api/mail/me/password`。自助面 MUST 要求登录且
具备 `mail.basic` 能力，并只返回/操作当前账号自己的内部工作邮箱；external 账号 MUST NOT
获得工作邮箱。`GET` 返回地址、状态、配额/用量、别名、webmail URL 与 IMAP/SMTP 参数；
无邮箱 SHALL 返回 404 `E_MAIL_NOT_FOUND`。密码重置 MUST 校验当前 FDE2E 密码、生成新随机邮箱
app password、调用邮件引擎生效，并只在响应中一次性返回明文；邮箱密码 MUST 为每邮箱独立
app password，MUST NOT 跟随或同步 FDE2E 密码；明文 MUST NOT 出现在日志、审计或后续查询中。
重置 SHALL 按用户限流。`/api/mail/me` SHALL 为双受众（accounts 或 hive 受众浏览器会话均可，
以及令牌快速登录会话按 `mail:read` 作用域可读）；`POST /api/mail/me/password` MUST 仍由
浏览器会话并校验当前 FDE2E 密码完成，机器令牌或令牌快速登录会话 MUST 按既有浏览器仅限规则拒绝。

#### Scenario: 查看自己的邮箱

- **WHEN** 已登录且有 active 邮箱的用户请求 `GET /api/mail/me`
- **THEN** 返回自己的地址/配额/用量/客户端参数；不返回密码；不返回他人邮箱

#### Scenario: 无邮箱

- **WHEN** 已登录但无邮箱的用户请求 `GET /api/mail/me`
- **THEN** 返回 404 `E_MAIL_NOT_FOUND`，前端显示空态而非错误

#### Scenario: 密码重置

- **WHEN** 用户提交正确的当前 FDE2E 密码
- **THEN** 返回一次性新随机邮箱 app password；旧邮箱密码立即失效；FDE2E 密码不变且不发生同步；
  写 `mail.mailbox.password.reset` 审计（不含明文）；同一账号 5 次错误/小时（含并发在途）
  返回 429，校验串行执行避免 argon2 OOM

#### Scenario: 自助面能力门

- **WHEN** 已登录但缺少 `mail.basic` 的账号请求 `GET /api/mail/me` 或重置密码
- **THEN** 返回 403；重置密码在验证当前密码前即拒绝，不消耗 argon2

#### Scenario: 不接受 follow_hive 模式

- **WHEN** 用户请求 `POST /api/mail/me/password` 并提交 `mode=follow_hive`
- **THEN** 返回 400 `E_VALIDATION`，邮箱密码不变，不发生同步

#### Scenario: hive 域会话与令牌登录读取邮箱设置

- **WHEN** 已登录 `hive.fde2e.com` 的 internal 账号，或以带 `mail:read` 的 AI 员工令牌快速登录的会话，请求 `GET /api/mail/me`
- **THEN** 返回该账号自己的邮箱设置（不再 403「该接口只接受 accounts 用户端会话」）；hive 域 `/mail/settings` 页面可正常展示；令牌会话无 `mail:read` 时 403；external 仍 403

#### Scenario: 令牌会话重置邮箱密码被拒

- **WHEN** 令牌快速登录会话（非浏览器登录）请求 `POST /api/mail/me/password`
- **THEN** 返回 403 可读错误（需浏览器登录校验当前密码），邮箱密码不变
