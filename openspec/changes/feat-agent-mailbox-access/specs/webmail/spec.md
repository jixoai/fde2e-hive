# webmail Specification

## ADDED Requirements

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
