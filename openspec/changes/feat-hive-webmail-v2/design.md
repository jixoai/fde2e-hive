# Design: feat-hive-webmail-v2

## 1. 已选方向

- **视觉/IA：方向 A · Focus Inbox**（`design/webmail/direction-a-focus.html`，桌面/移动截图已评审）。
- 吸收 B 的批量操作条与快捷键作为渐进增强；C 的会话卡片只用于长线程展开，不作为默认首页。
- 实现只映射 shadcn 官方件 + solid-glass 语义令牌；`design/webmail/tokens.css` 仅设计物，禁止复制进 `apps/web`。

## 2. BFF 鉴权（spike 结论，必须遵守）

- Hive session → 控制面 mailbox.address → 生成 **master-user token**：
  `username = <mailbox.address>%<MAIL_ADMIN_USER>`，`password = MAIL_ADMIN_PASSWORD`。
- 该 token 的 JMAP scope 仅目标邮箱；读写、附件、`EmailSubmission/set`、`Quota/get`、EventSource 均可用。
- 不能用管理员 token 直接做 EventSource（只订阅管理员自己账号）；管理员 token + accountId 只作普通读写兜底。
- 目标地址只从控制面解析；禁止客户端传 accountId/邮箱；地址含 `%` 直接拒绝。
- JMAP base 固定内部 `MAIL_ENGINE_URL`（容器内 `http://stalwart:8080`），不能用 session 里的公网 `mail.fde2e.com/jmap/`（当前指向 SnappyMail）。

## 3. 发送与 Sent

- `EmailSubmission/set` 成功后 Stalwart **不会**自动写 Sent；`onSuccessUpdateEmail` 不支持。
- BFF 必须显式 `Email/set` 把邮件移入 Sent（`mailboxIds/{sent}=true`、移除 `$draft`、加 `$sent`）。
- 发送与 Sent 写入分两步：提交成功但 Sent 写入失败时只重试 Sent 写入，禁止重新提交造成重复发送。
- 幂等：客户端 requestId + BFF 内存/DB 幂等键；失败透出 `deliveryStatus.smtpReply`。

## 4. 实时

- EventSource 用 master-user token；事件 `StateChange.changed` 含 `Mailbox`/`Email` state。
- 连接后无初始状态：先 `Mailbox/get` + `Email/query` 建基线；断线用 `Email/changes` / `Email/queryChanges` 续传。
- BFF SSE 转发给浏览器；心跳/重连；禁 30s 轮询主通道。

## 5. 限制与安全

- 上传 50MB、附件 50MB、JMAP 请求 10MB、并发 4、单请求 16 calls、全文索引约 2s 延迟。
- HTML：服务端 sanitize；客户端 sandbox iframe；CSP；远程图片默认禁，用户显式加载。
- 附件下载 `Content-Disposition: attachment` + `X-Content-Type-Options: nosniff`。
- JMAP id 是短字符串（非 UUID），按 opaque string。

## 6. API 契约（L4 实现）

- `GET /api/mail/webmail/session` → address/quota/status/followsHive
- `GET /api/mail/webmail/mailboxes`
- `GET /api/mail/webmail/emails?mailbox=&position=&limit=&search=&thread=`
- `GET /api/mail/webmail/emails/{id}`
- `POST /api/mail/webmail/emails/{id}/keywords`
- `POST /api/mail/webmail/emails/{id}/move`
- `POST /api/mail/webmail/send`
- `GET/POST /api/mail/webmail/attachments`
- `GET /api/mail/webmail/events`（SSE）
- `GET /api/mail/webmail/identities`
- 所有响应 `Cache-Control: no-store`；错误统一 `E_WEBMAIL_*`。

## 7. 验收

- 方向 A 1440/390 截图；五态；发送/读信/附件/搜索/SSE E2E；P0/P1=0。
- 性能：首屏、分页、附件、SSE 重连；BFF 不缓存邮件正文到磁盘。
