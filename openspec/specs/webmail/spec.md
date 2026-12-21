# webmail Specification

## Purpose
让已登录账号通过同源 BFF 安全地读写自己的邮箱：列表、读信、写信、附件、实时事件，以及显式同意后的远程图片代理。

## Requirements

### Requirement: 远程图片同源代理

Webmail SHALL 在用户显式同意加载远程图片后，通过 Hive 同源代理
`GET /api/mail/webmail/images?url=...` 获取图片；MUST NOT 让浏览器直连发件人外域。
代理 MUST 只允许当前登录会话且绑定当前邮箱，MUST 拒绝非 http/https、非 80/443、
环回/私网/链路本地/云元数据地址与非法重定向，MUST 限制 10 秒、8 MiB 与图片 MIME 白名单，
且 MUST NOT 转发 Cookie/Authorization。默认未同意时 MUST 继续阻止远程图片并保留 `data-blocked-src`。

#### Scenario: 显式加载远程图片

- **WHEN** 用户点击「加载远程图片」，邮件含 `https://cdn.example/a.png`
- **THEN** HTML 中 `img src` 指向 `/api/mail/webmail/images?url=...`；图片由 BFF 抓取并返回，
  浏览器不直接请求 `cdn.example`

#### Scenario: 私网/元数据地址被拒绝

- **WHEN** 代理收到 `http://127.0.0.1/`、`http://10.0.0.1/` 或 `http://169.254.169.254/`
- **THEN** 返回 400，不发起连接；重定向到这些地址同样被拒绝

#### Scenario: 默认阻止远程图片

- **WHEN** 用户未点击加载
- **THEN** HTML 不含可请求的远程 `src`，只保留 `data-blocked-src` 与拦截计数

### Requirement: 账号绑定的 Webmail BFF

Hive SHALL 提供 Webmail BFF，把已登录 Hive 会话绑定到当前账号的唯一 mailbox；BFF MUST
固定 Stalwart `accountId`，只允许读取/修改该 mailbox，不得接受客户端传入的任意 accountId。
无 mailbox/pending/停用 MUST 返回可读错误。

#### Scenario: 只能访问自己的邮箱

- **WHEN** 已登录用户请求任意 webmail 列表/读信/发送接口
- **THEN** BFF 使用服务端解析的 accountId；伪造 accountId/邮件 id 跨账号访问被拒

#### Scenario: 未开通邮箱

- **WHEN** 账号没有 mailbox 或 mailbox 为 pending
- **THEN** 返回 404/409 可读错误；不调用 JMAP 或返回空态说明

### Requirement: 读信/写信/搜索/附件

Webmail SHALL 提供邮箱列表、线程/邮件列表、读信、写信/回复/转发、搜索与附件上传下载。
HTML 正文 MUST 经过服务端 sanitize，客户端 MUST 在 sandbox iframe 中渲染；远程图片默认
不加载；附件 MUST 有类型/大小限制。发送 MUST 写审计，失败 MUST 可读且可重试。

#### Scenario: 读信安全渲染

- **WHEN** 邮件 HTML 含脚本/事件属性/远程图片
- **THEN** 脚本不执行；图片默认不请求；用户可显式加载

#### Scenario: 发送与失败

- **WHEN** 用户发送带附件的邮件
- **THEN** Stalwart 接受并进入已发送；附件超限/地址非法返回可读错误；审计记录 mailbox/消息 id

### Requirement: 实时与五态

Webmail SHALL 使用 SSE/EventSource 推送新邮件与未读数变化，断线使用 changes 游标重连；
MUST NOT 以 30 秒级轮询作为主通道。长连接 MUST 每 30 秒复查会话，登出/封禁/过期后立即关闭。
页面 MUST 覆盖加载/空/错误/权限不足/成功五态，375/390 宽度可用。

#### Scenario: 会话失效关闭 SSE

- **WHEN** SSE 连接期间会话被登出、封禁或过期
- **THEN** 最长 30 秒内连接关闭，不再推送后续邮件事件

#### Scenario: 新邮件到达

- **WHEN** 外部邮件投递到当前 mailbox
- **THEN** 已打开页面在秒级收到 SSE 事件并更新列表/未读数；断线重连不丢消息

### Requirement: 管理员代读 AI 员工邮箱

Webmail SHALL 允许管理员在浏览器会话中按 `mailboxId` 代读一个非删除邮箱；代读 MUST 仅
对通过 `requireAdminConsole` 且具备 `mail:admin` scope 的调用者开放，MUST NOT 接受自服务
API 令牌或非管理员。代读 MUST 复用同一套 BFF 与邮箱作用域，SSE、附件下载与远程图片代理
MUST 都携带同一作用域；退出代读后 MUST 回到调用者自己的邮箱。

代读会话首次建立时 SHALL 写 `mail.webmail.open` 审计，包含目标邮箱 id/地址、owner 快照
与请求 IP/UA；审计写失败 MUST NOT 阻止读取。

#### Scenario: 管理员打开 agent 邮箱

- **WHEN** 管理员从邮箱管理点击「打开邮箱」进入 `/mail?mailbox=<id>`
- **THEN** Webmail 显示目标地址与代读横幅，可读取该邮箱的文件夹、邮件与附件；
  审计出现 `mail.webmail.open`

#### Scenario: 非管理员或令牌越权

- **WHEN** 普通账号或自服务 API 令牌携带 `mailboxId` 请求任意 Webmail 接口
- **THEN** 返回 403，不调用 JMAP，也不区分目标邮箱是否存在

#### Scenario: 目标邮箱不可用

- **WHEN** `mailboxId` 指向不存在、已删除、pending 或 suspended 的邮箱
- **THEN** 返回可读的 404/409 错误；管理员自己的邮箱解析不受影响

#### Scenario: 退出代读

- **WHEN** 管理员点击「退出代读」
- **THEN** Webmail 回到当前账号自己的邮箱，后续请求不再携带 `mailboxId`

### Requirement: 邮件正文视觉保真与安全渲染

Webmail 读信 iframe MUST NOT 对邮件表格单元格注入边框或内边距等改变邮件设计的默认样式；
MUST 保留经过 sec 清洗的邮件内联 `style` 与安全内联 SVG 子集。清洗 MUST 拒绝脚本、
事件属性、外链 `href`/`url(...)` 与危险 CSS（`url(`、`expression(`、`@import`、`var(`、
反斜杠转义等）。`<style>` 块 MAY 继续丢弃。

隐藏跟踪像素（`display:none` / `visibility:hidden` 或 1×1 远程图片）MUST 被丢弃且 MUST NOT
计入「远程图片已拦截」数量或触发加载横幅。

#### Scenario: 表格布局邮件无多余边框

- **WHEN** 邮件用嵌套 `<table>` 布局，不含任何 `border` 属性
- **THEN** 读信正文不出现 iframe 注入的单元格边框；邮件自身内联边框/圆角/背景按原样呈现

#### Scenario: 内联 SVG 与隐藏 preheader

- **WHEN** 邮件的 logo 是内联 `<svg>`，且含 `display:none` 的 preheader 文本
- **THEN** SVG 正常渲染、preheader 保持隐藏；SVG 内的脚本与事件属性被移除

#### Scenario: 只有跟踪像素时不弹横幅

- **WHEN** 邮件唯一远程图片是 `display:none` 的 1×1 跟踪像素
- **THEN** 该节点被丢弃，`blockedCount=0`，不显示「远程图片已拦截」横幅
