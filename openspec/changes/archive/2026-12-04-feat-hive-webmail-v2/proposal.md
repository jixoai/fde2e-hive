# Proposal: feat-hive-webmail-v2（自研 Hive Webmail）

## Why

当前 Webmail 是 SnappyMail 原厂主题，和 Hive 的设计语言、账户体系、移动端体验割裂；
Stalwart 已提供完整 JMAP（Mailbox/Email/Identity/Submission/EventSource），并且管理员
JMAP 可按 `accountId` 访问用户邮箱。继续把 Webmail 外包给第三方，会让“邮箱作为账户内核”
的体验断在最后一公里。

本 change 用 Hive 现有 React + shadcn + solid-glass 重做 Webmail，直接消费 Stalwart JMAP，
先以 feature flag/alpha 子域上线，验收后切换 `mail.fde2e.com`，SnappyMail 保留回滚窗口。

## What Changes

- **BFF**：Go `server/internal/httpapi/webmail.go` + `server/internal/webmail/`，按 Hive session
  解析当前账号唯一 mailbox，固定 `accountId` 调 Stalwart JMAP；只暴露白名单方法，禁止通用
  JMAP 代理；发送/附件/搜索/分页全部走 BFF。
- **实时**：Stalwart JMAP EventSource/StateChange 优先，BFF SSE 转发；断线重连用 changes
  游标，不做 30s 轮询。
- **前端**：`/mail` 变 Webmail（邮箱侧栏 + 线程列表 + 阅读窗 + 写信/回复/转发 + 附件 +
  搜索 + 未读/星标），五态、375/390 移动端、键盘可达；设置页保留原邮箱设置。
- **设计**：OpenDesign 先出 IA/视觉方向，选定后用 shadcn 官方件 + solid-glass 实现；
  禁止手写仿制组件/硬编码颜色。
- **安全**：HTML sanitize + iframe sandbox + CSP；默认禁远程图片；附件类型/大小/病毒面
  由 Stalwart 限制；发送写审计；BFF 只允许当前账号 mailbox。
- **Cutover**：alpha 子域验收 → `mail.fde2e.com` 切到 Hive Webmail/跳转 → SnappyMail 停用，
  保留一个发布窗口的回滚开关。

## Impact

- 新增 Go 包/HTTP 操作/OpenAPI；新增前端路由与组件；可能新增 migration（仅 webmail 偏好/
  草稿元数据，尽量复用 JMAP）。
- 部署：OpenResty vhost/重定向、feature flag、alpha 子域；SnappyMail 容器保留/最终停用。
- 不改变：Stalwart 数据面、IMAP/SMTP 客户端、现有邮件数据。

## Non-goals

- 不复刻 Stalwart 原厂 admin；不实现 SMTP/IMAP 协议栈。
- 首版不做日历/通讯录/团队共享邮箱/PGP。
- 不做邮件数据迁移（同一 Stalwart 存储）。
- 不在本 change 实现邮箱登录/OTP（→ feat-hive-email-identity）。
