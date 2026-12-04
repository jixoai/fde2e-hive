# Tasks: feat-hive-webmail-v2

## 0. Spike（先验证再写 UI）

- [x] 0.1 JMAP 能力探测：`Mailbox/get|query`、`Email/query|get|set`、`Identity/get`、
  `EmailSubmission/set`、blob upload/download、`/jmap/eventsource`
- [x] 0.2 BFF 鉴权：Hive session → account → 唯一 mailbox → 固定 accountId；越权/无邮箱/停用
  的响应矩阵
- [x] 0.3 HTML/附件安全：sanitize、iframe sandbox、远程图片默认关闭、大小/类型限制
- [x] 0.4 设计（方向 A 选定；B 批量/快捷键吸收）：OpenDesign brief + 2–3 方向；选定后落 `design/webmail/`；五态/移动端/写信
- [x] 0.5 输出 spike 报告 + API 契约 + 安全评审（`spike.md`） + API 契约 + 安全评审；未通过不进入 1

## 1. BFF

- [x] 1.1 `GET /api/mail/webmail/session`：邮箱地址/配额/能力/pending 状态
- [x] 1.2 `GET /api/mail/webmail/mailboxes`
- [x] 1.3 `GET /api/mail/webmail/emails`（mailbox/position/limit/search/thread）
- [x] 1.4 `GET /api/mail/webmail/emails/{id}`（headers/body/attachments）
- [x] 1.5 `POST /api/mail/webmail/emails/{id}/keywords|move`
- [x] 1.6 `POST /api/mail/webmail/send`（Email/set + EmailSubmission/set；写审计）
- [x] 1.7 `GET/POST /api/mail/webmail/attachments`（upload/download 代理）
- [x] 1.8 `GET /api/mail/webmail/events`（SSE；changes 游标；重连）
- [x] 1.9 错误映射/限流/no-store/OpenAPI/测试

## 2. 前端 MVP

- [x] 2.1 Webmail shell：邮箱侧栏/线程列表/阅读窗/写信；`/mail` 入口 + 设置页
- [x] 2.2 读信：HTML 安全渲染、附件下载、引用折叠、未读/星标
- [x] 2.3 写信/回复/转发：收件人补全、主题、正文、附件、发送失败可读
- [x] 2.4 搜索/分页/空态/加载/错误/权限/停用五态
- [x] 2.5 SSE（已上线；2026-12-04 生产 390 截图无横向溢出） 新邮件/未读数；断线重连；移动端 375/390
- [x] 2.6 组件复用 shadcn 官方件 + solid-glass；OpenDesign 方向映射；无手写仿制

## 3. 对等与 cutover

- [x] 3.1 草稿/已发送/垃圾箱/归档/标签/批量/签名/身份
  - 2026-12-04 已上线批量操作：列表多选/全选本页、已读/未读、星标/取消、归档、删除；
    顺序执行 keywords/move，完成后清空选择；归档/删除后清空当前读信。
  - 生产 smoke：真实邮箱 6 行均出现选择框；选中 1 封后工具栏显示 1 封已选与 5 个动作；
    取消选择后工具栏消失（未执行任何变更）。
  - 2026-12-04 身份/签名接线：写信读取 `textSignature`，签名插在引用/转发块之前；
    多身份时显示发件身份选择器；发送携带 `identityId`。
  - 2026-12-04 签名编辑：`/mail/settings` 新增签名卡片，`PATCH /api/mail/webmail/identities/{id}`
    经 JMAP Identity/set 持久化；生产 E2E 保存 → 刷新仍在 → 清空恢复通过。
  - 2026-12-04 草稿持久化：写信 1.5s 防抖自动保存、关闭时落库、「存草稿」显式保存；
    草稿箱行直接打开续写，收件人/主题/正文/附件原样恢复；发送成功后 BFF 删除旧草稿。
    `POST /api/mail/webmail/drafts`（带 draftId 先建新快照再删旧）与
    `DELETE /api/mail/webmail/drafts/{id}`（校验目标必须是草稿，普通邮件不可删）。
    生产 E2E：自动保存 → 关闭 → 草稿箱出现 → 重开内容一致 → 修改后仍只有一行且为新正文
    → 批量删除后列表不再出现。Go 全量/vet/spec/CLI 新鲜度、Web 554 tests、typecheck、
    lint 0/0、build 全绿。
  - 2026-12-04 读信/列表联动修复（草稿替换会更换 JMAP id）：切换邮箱或搜索时跳过
    上一作用域 placeholder 的自动选中；选中项不在当前列表时自动清除并回退到首行，
    避免读信窗请求已消失的 id 而显示「邮件不存在」；草稿箱/已发送/归档/垃圾箱使用
    各自空态文案。生产复测：草稿箱读信与列表一致，删除唯一草稿后草稿箱空态 +
    空读信区同时出现。
  - 2026-12-04 标签管理：`POST/PATCH/DELETE /api/mail/webmail/mailboxes[/{id}]` 经 JMAP
    Mailbox/set 创建/重命名/删除自定义标签（系统 role 一律拒绝）；读信「移动」菜单新增
    「标签…」，`POST /emails/{id}/mailboxes` 只增减自定义 mailbox 成员关系，邮件仍留在收件箱。
    删除非空标签时先逐封解除成员关系（仅属于该标签的邮件拒绝删除并提示先移动），再销毁标签。
    生产 E2E：创建 → 重命名 → 套在收件箱邮件上 → 标签箱 1 封 → 删除非空标签 → 标签消失且
    邮件仍在收件箱；测试标签已清理。Web 60 files / 558 tests、typecheck、lint 0/0、build 全绿。
  - 顺带修复：读信「移动」菜单 `DropdownMenuLabel` 缺 `DropdownMenuGroup`，点击会触发
    Base UI error #31 白屏；已包裹 Group，生产复测菜单与标签入口正常。
- [x] 3.2 联系人补全/最近收件人；通知/快捷键
  - 2026-12-04 最近收件人：`GET /api/mail/webmail/recipients?limit=20` 从「已发送」最近 50 封
    去重提取 To/Cc，写信收件人/抄送/密送输入接入原生 datalist 补全。
    生产 smoke：接口返回 5 个地址，写信 datalist 同步 5 个选项。
  - 2026-12-04 桌面通知：侧栏 opt-in「开启桌面通知」；仅在标签页隐藏且未读增长时提示
    「邮箱 + N 封未读」，不暴露发件人/主题。生产 smoke：默认态显示开启按钮，
    授权后显示「桌面通知已开启」。
  - 2026-12-04 已上线键盘快捷键：`c` 写邮件、`r` 回复、`f` 转发、`j/k` 上下封、
    `e` 归档、`#` 移入垃圾箱、`/` 聚焦搜索；输入框/弹窗内不劫持。
  - 生产 smoke：`j` 选中行从 hiveowner 邮件切到登录验证码邮件；`r` 打开已填收件人的回复；
    `/` 聚焦搜索框。Web 544 tests、typecheck、lint、build 全绿。
  - 2026-12-04 快捷键帮助：侧栏「快捷键」打开 Webmail 键位表（c/r/f/j/k/e/#//?/Esc），
    显式说明 `?` 打开的是控制台全局说明；任何 dialog 打开时列表快捷键不再穿透。
    生产 smoke：`?` 打开全局说明、侧栏打开 Webmail 键位表、关闭后 `c` 正常写信。
    Web 60 files / 556 tests、typecheck、lint 0/0、build 全绿。
  - 2026-12-04 通讯录：`GET/POST /api/mail/webmail/contacts`、`DELETE /contacts/{id}` 经
    JMAP Contacts 读写默认地址簿（ContactCard/query|get|set，最多 200 条）；`/mail/settings`
    新增通讯录卡片可添加/删除；写信 datalist 先合并通讯录、再合并最近收件人并去重。
    生产 E2E：添加 → 刷新仍在 → 写信 datalist 出现 → 删除 → 刷新消失 → datalist 移除。
    Go 全量/vet/spec/CLI、Web 60 files / 557 tests、typecheck、lint 0/0、build 全绿。
- [x] 3.3 验收：production cutover 取代 alpha 子域；1440/390 × 亮/暗 4 张截图；P0/P1=0
  - 2026-12-04 生产复测：FCP 84–240ms、列表 871–1041ms、390/1440 无横向溢出；
    批量选择框/移动端布局无裁剪。报告 https://hive.fde2e.com/webmail-acceptance/report.html
    证据：`qa/webmail-acceptance/`（metrics + report + shots）。
  - 视觉复核修复：移动端写信 FAB 在滚动视口外预留 80px，不再遮挡最后一行的星标/时间；
    行选择框加深描边，亮暗主题对比度可辨；390 亮暗重截复核通过。
- [x] 3.4 `mail.fde2e.com` 切换/跳转；SnappyMail 停用与回滚开关
- [x] 3.5 真实收发/附件/搜索 E2E；报告；归档；部署

## 4. 验证

- [x] 4.1 Go/Web/spec/OpenSpec 全绿；Webmail 独立 security 复核 P0/P1=0
  - 2026-12-03 自检发现并修复：任意 PAT（即使只有 `account:read`）可通过 BFF 读取邮箱；
    现 `webmailMailbox` + router 级 webmail 守卫拒绝机器凭据（403），覆盖 raw upload；
    补 `TestWebmailRejectsMachineCredentials`（session/mailboxes/upload，引擎零调用）。
  - 独立复核结论：P0=0，P1×1（PAT 边界）已修复并生产验证；P2 转入 hardening backlog
    （远程图片代理、发送/上传限流、SSE 会话复检、JMAP 明文 HTTP 等）。
  - 同批 P2 修复：`mail-me`/邮箱改密拒绝机器凭据；附件名剥离 bidi/C0/C1 控制符；生产 vhost 加 HSTS。
  - 发送/上传按账号限流：send 30/min、upload 20/min（burst 10），429 + Retry-After；
    生产实测连续上传第 12 次起 429。
- [x] 4.4 SSE 会话复检：每 30s 用 session hash 复查，登出/封禁/过期即关闭流
- [x] 4.5 同源 scheme 比较：Origin 的 scheme 必须与请求 scheme（信任代理的 X-Forwarded-Proto）一致
- [x] 4.2 性能：首屏、列表分页、附件、SSE 重连；内存不超限
  - 2026-12-04 生产（经 SSH 隧道 + 同 commit dist）：first-paint 32–52ms、FCP 96–108ms、
    `/mail` 列表可见 898–901ms、390/1440 无横向溢出；API 容器 15.6 MB。
  - 2026-12-04 03:10 生产补测附件/SSE（SSH SOCKS5，真实 TLS+BFF）：列表 25 封 TTFB 344ms；
    1 MiB 附件上传 TTFB 1332ms、下载 TTFB 663ms/total 952ms；SSE 首次 TTFB 240ms、
    重连 TTFB 450ms（`retry:3000`）；API 10.0 MB、宿主 available 742 MB。
    数据：`.agents/reports/hive/webmail-acceptance/perf-attachments-sse.json`。
- [x] 4.3 回滚演练（SnappyMail 127.0.0.1:8808 保留；vhost pre-deploy 备份）：feature flag 切回 SnappyMail；无数据丢失
