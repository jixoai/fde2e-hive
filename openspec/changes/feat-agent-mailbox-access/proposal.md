# Proposal: feat-agent-mailbox-access

## Why

AI 员工邮箱（`owner_type=agent`）按设计没有 Hive 账号，密码只用于 IMAP/SMTP。管理员重置
密码后，界面只说「交给邮箱使用者」，没有说明登录入口；实测管理员随后用该地址登录 Hive，
得到 `invalid_credentials`（审计可证），误判为密码失效。同时，`/mail` 只解析当前账号
自己的邮箱，管理员没有任何网页路径查看 AI 员工收到的邮件。

结果是：密码有效但体验上「登不进去」，AI 员工邮箱在网页端不可见、不可核验。

## What Changes

1. **明确凭据用途**：邮箱管理的密码重置对话框对 `agent` 邮箱显示 IMAP/SMTP 连接参数与
   「不能登录 Hive 控制台」的说明；列表行标注「客户端登录」。
2. **管理员网页代读**：邮箱管理为 `agent` 邮箱提供「打开邮箱」，跳转
   `/mail?mailbox=<id>`；Webmail BFF 在管理员会话 + `mail:admin` scope 下按 id 解析目标
   邮箱，其他任何身份仍只能解析自己的邮箱。
3. **审计**：管理员打开代读会话时写 `mail.webmail.open`，记录目标邮箱、发起账号、IP/UA。
4. **前端可见性**：代读模式在 Webmail 顶部显示目标地址与退出入口，所有 Webmail 请求
   （含 SSE、附件下载、远程图片）都带同一个 `mailboxId` 作用域。

## Impact

- 影响规格：`webmail`（新增管理员代读 Requirement）、`mail-service`（凭据用途说明）。
- 影响代码：`server/internal/httpapi/{middleware,webmail}.go`、`server/internal/webmail/service.go`、
  `apps/web/src/lib/{webmail-api,webmail-hooks}.ts`、`apps/web/src/routes/{mail-page.tsx,admin/mailboxes-page.tsx}`。
- 安全边界：代读仅管理员浏览器会话（或 CLI 签发的管理员令牌）可用；普通账号、自服务
  API 令牌与非管理员一律 403，且不能通过 `mailboxId` 越过自己的邮箱。
- 非目标：不改变 agent 邮箱没有 Hive 账号的设计，不把邮箱密码变成 Hive 密码。
