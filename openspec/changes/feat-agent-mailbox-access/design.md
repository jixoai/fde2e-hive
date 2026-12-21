# Design: feat-agent-mailbox-access

## 1. 作用域选择

`/mail` 的所有请求都走唯一的 `webmailMailbox(ctx)` 解析点。代读不引入新会话、cookie 或
临时 token：前端在 URL 上带 `mailboxId`，`requestMetaMiddleware` 把该值收进
`requestMeta.WebmailMailboxID`，解析点集中判定。

- 查询参数而非自定义头：SSE（`EventSource`）、附件 `<a href>`、远程图片 `<img src>` 无
  法携带自定义头；查询参数对三类通道都成立。
- 值只允许 UUID（与 `validateMailID` 同规则），长度有界；不落日志明文以外的敏感信息。

## 2. 授权

```
mailboxId 存在
  ├─ requireAdminConsole(ctx)  → 必须是管理员；自服务 PAT 一律 403
  ├─ requireScope(mail:admin)  → CLI 签发的管理员令牌也需 mail:admin
  └─ webmail.ResolveMailbox(id) → 状态 active、地址可安全用于 master auth
否则
  └─ webmail.Resolve(session.AccountID)  → 现有行为，保持不变
```

`requireAdminConsole` 已拒绝自服务 API 令牌；这保证「管理员代读」不是一条新的机器凭据
通道。解析目标邮箱时不检查调用者的 `mail.basic`（管理员看的是目标邮箱，不是自己的）。

## 3. 审计

只在 `GET /api/mail/webmail/session` 且处于代读模式时写 `mail.webmail.open`
（`mailboxId`、`address`、`ownerType`、`ownerRef`），避免每个邮件请求刷审计。
摘要走 `audit.Summary`；写失败不阻断读取（审计是观测，不是授权前提）。

## 4. 前端

`webmail-api.ts` 持有模块级 `mailboxScope`：

- `setWebmailMailboxScope(id | null)` 在 `/mail` 路由进入/离开时设置；
- `webmailFetch` 与所有 URL 构造函数（邮件详情、附件、远程图片、SSE）统一追加
  `mailboxId`；
- 代读时 `/mail` 顶部显示「管理员代读：<address>」与「退出代读」；退出即回到普通
  `/mail` 并清理作用域。

## 5. 凭据用途说明

`agent` 邮箱没有 Hive 身份，重置密码对话框直接给出 `client` 参数（来自邮箱 DTO 的
`client` 字段）与一句「用于 IMAP/SMTP 邮件客户端，不能登录 Hive 控制台」。为避免列表
DTO 膨胀，管理员列表打开 `includeClient`（仅配置，无密钥），详情/列表一致。

## 6. 失败与边界

- 目标邮箱不存在/已删除 → 404 `E_MAIL_NOT_FOUND`；`pending/suspended` → 409（复用现有
  webmail 错误映射）。
- 非管理员带 `mailboxId` → 403 `E_FORBIDDEN`，不泄露目标邮箱是否存在。
- 代读发送邮件仍受目标邮箱的每日发送配额与 `mail:send` 能力约束；审计 actor 是管理员
  账号，邮件 From 是目标地址。
