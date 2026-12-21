# Tasks: feat-agent-mailbox-access

## 1. 后端解析与授权

- [x] 1.1 `requestMeta` 增加 `WebmailMailboxID`，由 `requestMetaMiddleware` 从
      `mailboxId` 查询参数收取（去空白、长度 ≤64）。
- [x] 1.2 `webmail.Service.ResolveMailbox(ctx, id)`：按 id 取非删除邮箱，校验
      `active` 状态与地址可用于 master auth；错误复用 `ErrNoMailbox/ErrMailboxPending/
      ErrMailboxSuspended/ErrAccountInvalid`。
- [x] 1.3 `webmailMailbox(ctx)`：有 `mailboxId` 时走 `requireAdminConsole` +
      `requireScope(mail:admin)` + `ResolveMailbox`；无值时保持 `Resolve(accountID)`。
- [x] 1.4 `GET /api/mail/webmail/session` 在代读模式写 `mail.webmail.open` 审计
      （目标邮箱、地址、owner 快照、IP/UA）；写失败只记日志，不阻断。

## 2. 前端代读作用域

- [x] 2.1 `webmail-api.ts` 增加 `setWebmailMailboxScope/getWebmailMailboxScope`，
      `webmailFetch`、`webmailEmailPath`、`webmailAttachmentUrl`、远程图片与 SSE URL
      统一追加 `mailboxId`。
- [x] 2.2 `/mail` 路由读取 `?mailbox=`，进入时设置作用域、卸载时清理；把目标地址传给
      `WebmailWorkspace` 显示「管理员代读」横幅与「退出代读」。
- [x] 2.3 邮箱管理列表对 `agent` 且 `active` 的邮箱提供「打开邮箱」，跳转
      `/mail?mailbox=<id>`。

## 3. 凭据用途说明

- [x] 3.1 管理员邮箱列表返回 `client` 配置（IMAP/SMTP host/port/secure/username）。
- [x] 3.2 重置密码对话框对 `agent` 邮箱显示「密码用于 IMAP/SMTP，不能登录 Hive
      控制台」与连接参数；列表行标注「客户端登录」。

## 4. 验证

- [x] 4.1 Go：解析点单测覆盖管理员代读成功、非管理员 403、自服务令牌 403、目标
      pending/suspended、目标不存在；`go test ./...`。
- [x] 4.2 Web：`webmail-api` 作用域 URL 单测、`/mail?mailbox=` 横幅与请求参数、
      邮箱管理「打开邮箱」与说明文案；`vp test`、`tsc`、`vp lint`。
- [ ] 4.3 生产验证：用真实 agent 邮箱打开 `/mail?mailbox=...`，确认能看到收件箱、
      退出后回到自己的邮箱；审计出现 `mail.webmail.open`。
- [x] 4.4 `openspec validate --strict`、`spec check`、OpenAPI 重新生成。
