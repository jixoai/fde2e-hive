# webmail Specification

## ADDED Requirements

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
