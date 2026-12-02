# JMAP Spike — feat-hive-webmail-v2

> 日期：2026-12-02 · 环境：Stalwart v1.2.2（`fde2e-hive-stalwart`）· 只读/临时验证
> 结论先行：**BFF 用 Hive session + 管理员固定 accountId 做读写可行；EventSource 不可行。**
> 实时必须使用 Stalwart 的 **master-user Basic 认证**（`目标邮箱%管理员`）拿到目标账号作用域的
> token；管理员 token 的 EventSource/WebSocket 只覆盖管理员自己的账号。

## 0. 结论摘要

| 问题 | 结论 |
|---|---|
| Hive session + 管理员 JMAP 固定 `accountId` 是否可行 | **读写可行**：`Mailbox/get`、`Mailbox/query`、`Email/query`、`Email/get`、`Identity/get`、`Quota/get`、`Email/set`、`EmailSubmission/set`、blob upload/download 均可用 admin token + 目标 `accountId`。但 EventSource 不行。 |
| EventSource 是否支持管理员跨账号 | **不支持**。admin 的 EventSource 只收到 admin 自己账号（`b`）的 StateChange；对临时账号的修改 0 事件，`accountId` 查询参数被忽略。源码同样以 `access_token.member_ids()` 订阅。 |
| 发送/附件是否有阻塞 | **无协议阻塞**。`EmailSubmission/set` 可用；附件 50 MB 上限；blob 上传/下载可用。两个实现注意点：`onSuccessUpdateEmail` 不被支持；服务端**不会自动**写入 Sent，BFF 必须在提交成功后显式移动/复制到 Sent。 |
| 实时推荐方案 | BFF 用 **master-user token** 打开目标邮箱的 EventSource，再以 SSE 转发给浏览器；同一 mailbox 只开一条上游连接，多标签页 fanout。 |
| BFF 鉴权 | 目标地址只从 Hive 控制面解析，绝不接受客户端 `accountId`；master username 由服务端拼接并校验。 |
| 关键限制 | 上传 50 MB、单封附件 50 MB、单次请求 10 MB、并发 4、单请求 16 calls；全文索引约 2 秒延迟。 |
| 临时数据 | 所有临时 Stalwart 账号已 destroy；复查仅剩 `admin`（`b`）与 `hiveowner`（`g`）。 |

## 1. 环境与访问方式

| 项 | 值 |
|---|---|
| Stalwart 版本 | `stalwartlabs/stalwart:v1.2.2-alpine` |
| 宿主 JMAP admin | `http://127.0.0.1:8809`（`HIVE_MAIL_ADMIN_PORT`，仅回环） |
| 容器内 JMAP | `http://stalwart:8080`（`MAIL_ENGINE_URL`） |
| 管理员账号 | `admin@fde2e.com`（account id `b`，Admin） |
| 用户账号 | `hiveowner@fde2e.com`（account id `g`，User） |
| 域名 | `fde2e.com`（domain id `b`） |
| 凭据来源 | `/opt/fde2e/hive/.env` 的 `MAIL_ADMIN_USER` / `MAIL_ADMIN_PASSWORD`；只在远端 shell source，未回显 |
| Session URL | 返回 `https://mail.fde2e.com/jmap/`、`.../jmap/eventsource/`、`.../jmap/upload/{accountId}/`、`.../jmap/download/...` |

> **重要**：Session 返回的公网 URL 当前指向 OpenResty → SnappyMail，不是 Stalwart JMAP。
> BFF 必须使用 `MAIL_ENGINE_URL`（容器内 `http://stalwart:8080`）拼接 `/jmap/`、`/jmap/upload/`、
> `/jmap/download/`、`/jmap/eventsource/`，不能使用 Session 返回的 URL。

## 2. 能力矩阵

| 能力 | 结果 | 备注 |
|---|---|---|
| `Mailbox/get` | 通过 | 5 个默认邮箱：Inbox/Junk/Trash/Drafts/Sent；含 `totalEmails`/`unreadEmails`/`role` |
| `Mailbox/query` | 通过 | 返回 `ids`；无 `total` |
| `Email/query` | 通过 | `limit`/`position`/`sort`/`calculateTotal`/`collapseThreads`；`queryState` |
| `Email/get` | 通过 | `properties`、`bodyProperties`、`textBody`/`htmlBody`/`bodyValues`、附件、`bodyStructure` |
| `Email/set` | 通过 | 创建草稿、更新 `keywords`、移动 `mailboxIds`、destroy |
| `Email/changes` | 通过 | `created`/`updated`/`destroyed`/`hasMoreChanges`/`updatedProperties` |
| `Email/queryChanges` | 通过 | `added[{id,index}]`、`removed`、`old/newQueryState` |
| `Thread/get` | 通过 | `emailIds`；线程列表可按 `threadId` 聚合 |
| `Identity/get` | 通过 | 每账号 1 个 identity；`name` 为空、`email` 为邮箱地址、签名空 |
| `EmailSubmission/set` | 通过 | 本地自投递返回 `delivered:"yes"`、SMTP 250；不自动写 Sent |
| `EmailSubmission/get/query` | 通过 | `undoStatus` 从 `pending` → `final`；含 `deliveryStatus` |
| Blob upload | 通过 | `POST /jmap/upload/{accountId}/`，`text/plain`/`image/png` 均验证 |
| Blob download | 通过 | `GET /jmap/download/{accountId}/{blobId}/{name}?accept=...` |
| `/jmap/eventsource/` | 通过（目标账号 token） | `types=*`、`ping`、`closeafter=state`；admin token 不跨账号 |
| WebSocket | 未实连，源码确认 | `wss://mail.fde2e.com/jmap/ws`；`supportsPush:true`；同样按 token `member_ids()` 订阅 |
| `Quota/get` | 通过 | 需 `urn:ietf:params:jmap:quota`；`hardLimit=536870912`（hiveowner 512 MiB） |
| 管理员按 `accountId` 访问 hiveowner | 通过（读写方法） | `Mailbox/get`/`Email/query`/`Identity/get` 均为 account `g` 数据 |
| master-user 目标账号 token | 通过 | `hiveowner@fde2e.com%admin@fde2e.com` + admin 密码 → session 只含 `g` |
| 第二邮箱密码/应用专用密码 | 不支持 | `x:Account/set` 明确返回 `Only one password credential is allowed.` |

## 3. 关键 JSON 形状

### 3.1 Session

```json
{
  "username": "admin@fde2e.com",
  "apiUrl": "https://mail.fde2e.com/jmap/",
  "eventSourceUrl": "https://mail.fde2e.com/jmap/eventsource/?types={types}&closeafter={closeafter}&ping={ping}",
  "uploadUrl": "https://mail.fde2e.com/jmap/upload/{accountId}/",
  "downloadUrl": "https://mail.fde2e.com/jmap/download/{accountId}/{blobId}/{name}?accept={type}",
  "state": "ff4ad8f8",
  "accounts": {
    "b": {
      "name": "admin@fde2e.com",
      "isPersonal": true,
      "accountCapabilities": {
        "urn:ietf:params:jmap:mail": {
          "maxMailboxesPerEmail": 100,
          "maxMailboxDepth": 10,
          "maxSizeMailboxName": 255,
          "maxSizeAttachmentsPerEmail": 50000000,
          "emailQuerySortOptions": ["receivedAt","size","from","to","subject","sentAt","hasKeyword","allInThreadHaveKeyword","someInThreadHaveKeyword"],
          "mayCreateTopLevelMailbox": true
        },
        "urn:ietf:params:jmap:submission": {
          "maxDelayedSend": 2592000,
          "submissionExtensions": {
            "FUTURERELEASE": [], "SIZE": [], "DSN": [], "DELIVERYBY": [],
            "MT-PRIORITY": ["MIXER"], "REQUIRETLS": []
          }
        }
      }
    }
  },
  "primaryAccounts": { "urn:ietf:params:jmap:mail": "b", "urn:ietf:params:jmap:submission": "b" },
  "capabilities": {
    "urn:ietf:params:jmap:core": {
      "maxSizeUpload": 50000000,
      "maxConcurrentUpload": 4,
      "maxSizeRequest": 10000000,
      "maxConcurrentRequests": 4,
      "maxCallsInRequest": 16,
      "maxObjectsInGet": 500,
      "maxObjectsInSet": 500,
      "collationAlgorithms": ["i;ascii-numeric","i;ascii-casemap","i;unicode-casemap"]
    },
    "urn:ietf:params:jmap:websocket": { "url": "wss://mail.fde2e.com/jmap/ws", "supportsPush": true }
  }
}
```

### 3.2 Mailbox/get（hiveowner，管理员按 accountId 只读）

```json
{
  "accountId": "g",
  "state": "sae",
  "list": [
    { "id": "a", "role": "inbox", "name": "Inbox", "totalEmails": 0, "unreadEmails": 0, "parentId": null },
    { "id": "d", "role": "drafts", "name": "Drafts", "totalEmails": 0, "unreadEmails": 0 },
    { "id": "e", "role": "sent", "name": "Sent Items" },
    { "id": "b", "role": "trash", "name": "Deleted Items" },
    { "id": "c", "role": "junk", "name": "Junk Mail" }
  ],
  "notFound": []
}
```

### 3.3 Email/query + pagination

```json
{
  "accountId": "t",
  "filter": { "inMailbox": "d" },
  "sort": [{ "property": "receivedAt", "isAscending": false }],
  "position": 0,
  "limit": 2,
  "calculateTotal": true
}
```

```json
{
  "accountId": "t",
  "queryState": "sai",
  "canCalculateChanges": true,
  "position": 0,
  "ids": ["maaaaad","iaaaaac"],
  "total": 3
}
```

- `position=2&limit=2` 返回剩余 1 封，说明分页可用。
- `Email/queryChanges`：`{"oldQueryState":"sai","newQueryState":"sam","removed":[],"added":[{"id":"qaaaaae","index":0}]}`。
- `Email/changes`：`{"created":[],"updated":["eaaaaab"],"destroyed":["iaaaaac"],"hasMoreChanges":false,"updatedProperties":null}`。

### 3.4 Email/get（正文 + 附件 + inline CID）

```json
{
  "accountId": "t",
  "list": [{
    "id": "eaaaaab",
    "blobId": "cc729...",
    "threadId": "b",
    "size": 1189,
    "receivedAt": "2026-12-02T03:23:48Z",
    "sentAt": "2026-12-02T03:23:47Z",
    "subject": "Webmail spike ...",
    "preview": "Hello from webmail spike. Plain body.",
    "hasAttachment": true,
    "mailboxIds": { "d": true },
    "keywords": { "$hasattachment": true, "$draft": true },
    "from": [{ "name": "Webmail Spike", "email": "spike@fde2e.com" }],
    "to": [{ "name": "Self", "email": "spike@fde2e.com" }],
    "textBody": [{ "partId": "2", "blobId": "cg729...", "type": "text/plain", "charset": "utf-8", "size": 37 }],
    "htmlBody": [{ "partId": "3", "blobId": "cg729...", "type": "text/html", "charset": "utf-8", "size": 39 }],
    "bodyValues": {
      "2": { "value": "Hello from webmail spike. Plain body.", "isTruncated": false },
      "3": { "value": "<p>Hello from <b>webmail spike</b>.</p>", "isTruncated": false }
    },
    "attachments": [{
      "partId": "4", "blobId": "ck729...", "size": 25, "name": "spike.txt",
      "type": "text/plain", "charset": "us-ascii", "disposition": "attachment", "cid": null
    }]
  }]
}
```

`bodyStructure` 为 `multipart/mixed` → `multipart/alternative`（text/plain + text/html）→ 附件；
inline 图片使用 `multipart/related`，附件项带 `cid:"logo@spike"`、`disposition:"inline"`。
**inline-only 的邮件 `hasAttachment` 返回 `false`**，UI 不能用它判断是否有附件，应看 `attachments[]`。

### 3.5 Identity/get

```json
{
  "accountId": "g",
  "list": [{
    "id": "b",
    "name": "",
    "email": "hiveowner@fde2e.com",
    "replyTo": null,
    "bcc": null,
    "textSignature": "",
    "htmlSignature": "",
    "mayDelete": true
  }]
}
```

`Identity.id` 是**账号内局部 id**（不同账号都可以是 `b`），不是全局唯一。BFF 应缓存
`accountId + identityId`；显示名 `name` 为空，需回退到 Hive 控制面的 display name 或地址。

### 3.6 Blob upload / download

```http
POST /jmap/upload/t/
Content-Type: text/plain

webmail spike attachment
```

```json
{ "accountId": "t", "blobId": "ectdafw1...", "type": "text/plain", "size": 25 }
```

```http
GET /jmap/download/t/ectdafw1.../spike.txt?accept=text/plain
-> 200, body bytes, content-type text/plain
```

### 3.7 EmailSubmission/set

请求：

```json
{
  "using": ["urn:ietf:params:jmap:core","urn:ietf:params:jmap:mail","urn:ietf:params:jmap:submission"],
  "methodCalls": [[
    "EmailSubmission/set",
    {
      "accountId": "t",
      "create": {
        "sub1": {
          "identityId": "b",
          "emailId": "iaaaaac",
          "envelope": {
            "mailFrom": { "email": "spike@fde2e.com" },
            "rcptTo": [{ "email": "spike@fde2e.com" }]
          }
        }
      }
    },
    "sub"
  ]]
}
```

响应：

```json
{
  "accountId": "t",
  "oldState": "n",
  "newState": "sae",
  "created": { "sub1": { "id": "b", "sendAt": "2026-12-02T03:29:56Z", "undoStatus": "pending" } }
}
```

随后 `EmailSubmission/get`：

```json
{
  "id": "b",
  "emailId": "iaaaaac",
  "identityId": "b",
  "threadId": "c",
  "envelope": { "mailFrom": { "email": "spike@fde2e.com" }, "rcptTo": [{ "email": "spike@fde2e.com" }] },
  "sendAt": "2026-12-02T03:29:56Z",
  "undoStatus": "final",
  "deliveryStatus": {
    "spike@fde2e.com": {
      "delivered": "yes",
      "smtpReply": "Code: 250, Enhanced code: 2.1.5, Message: OK",
      "displayed": "unknown"
    }
  },
  "dsnBlobIds": [],
  "mdnBlobIds": []
}
```

**注意**：

1. `onSuccessUpdateEmail` 返回 `invalidProperties`，Stalwart 不支持该字段。
2. 提交成功后原始邮件仍在 `drafts`；**Sent 邮箱为空**；发给自己的副本会作为新邮件进入 Inbox。
3. BFF 必须在提交成功后显式 `Email/set update`：`mailboxIds/{sentId}=true`、`keywords/$draft=null`、
   `keywords/$sent=true`。若该步骤失败，只重试移动/复制，不要重新提交（避免重复发送）。

### 3.8 EventSource

```http
GET /jmap/eventsource/?types=*&ping=1
Authorization: Basic <target@domain%admin@domain>:<admin-password>
```

```text
HTTP/1.1 200 OK
content-type: text/event-stream
cache-control: no-store
transfer-encoding: chunked

event: state
data: {"@type":"StateChange","changed":{"w":{"Mailbox":"sam","Email":"sam"}}}

event: state
data: {"@type":"StateChange","changed":{"w":{"Thread":"saq","Mailbox":"saq","Email":"saq"}}}
```

- `types`：`*` 或逗号列表（`Email,Mailbox`）；无效类型 → 400 `Invalid parameters`。
- `closeafter`：只接受 `state` / `no`；传数字 `1` → 400。
- `ping`：秒；服务端最小 30 秒（源码 `max(ping, 30)`，测试环境除外）。
- 连接后**不会**立即发送初始状态；BFF 连接后需主动 `Mailbox/get` + `Email/query` 建基线。
- 管理员的 EventSource 只收到 admin 账号 `b` 的事件；对临时账号 `u`/`w` 的修改 0 事件，
  `?accountId=...` 被忽略。源码：`subscribe_push_manager(access_token.member_ids(), types)`。
- 目标账号 token（master-user）的 EventSource 正常收到 `w`/`u` 的事件。

### 3.9 master-user 认证（实时关键）

Stalwart 支持 Basic 用户名格式：

```text
目标邮箱@domain%管理员@domain
```

实测：

```http
GET /jmap/session
Authorization: Basic base64("hiveowner@fde2e.com%admin@fde2e.com:<MAIL_ADMIN_PASSWORD>")
```

返回：

```json
{
  "username": "hiveowner@fde2e.com",
  "accounts": { "g": { "name": "hiveowner@fde2e.com" } },
  "primaryAccounts": { "urn:ietf:params:jmap:mail": "g", "urn:ietf:params:jmap:submission": "g" }
}
```

- 该 token 可直接做 `Mailbox/get`、`Email/query`、`Email/get`、`Email/set`、`EmailSubmission/set`、
  blob upload/download、`Quota/get`、EventSource；无需再传管理员 token。
- 前提：管理员账号具备 `Impersonate` + `Authenticate` 权限；当前 `admin@fde2e.com` 实测可用。
- 不存在的目标 → `401 {"title":"Unauthorized","detail":"You have to authenticate first."}`。
- 第二密码凭据被禁止（`Only one password credential is allowed.`），所以不能用「BFF 专用邮箱密码」
  方案；master-user 是当前版本可用路径。
- 用户名中的 `%` 是分隔符：目标地址必须来自 Hive 控制面并校验（禁止 `%`），不能由客户端传入。

## 4. 过滤器与搜索

在临时账号上创建两封邮件后实测（`Email/query filter`）：

| 过滤器 | 结果 |
|---|---|
| `{"inMailbox":"d"}` | 命中草稿箱全部 |
| `{"text":"SubjectOnlyZZZ"}` | 命中（主题 + 正文全文；**索引约 2 秒延迟**） |
| `{"text":"BodyOnlyYYY"}` | 命中正文 |
| `{"subject":"SubjectOnlyZZZ ..."}` | 命中 |
| `{"from":"<完整邮箱>"}` | 命中 |
| `{"from":"Alice"}` | 命中显示名 |
| `{"to":"bob@example.com"}` | 命中 |
| `{"hasKeyword":"$draft"}` / `{"notKeyword":"$seen"}` | 命中 |
| `{"hasAttachment":true}` | 仅非 inline 附件命中；inline-only 不算 |
| `{"before":"2030-01-01T00:00:00Z"}` / `{"after":"2020-01-01T00:00:00Z"}` | 命中 |
| `AND` / `OR` / `NOT` 组合 | 命中 |
| 创建后立即 `text` 查询 | **可能为空**；等待约 2 秒后命中 |

BFF 搜索建议：

- 列表默认用 `inMailbox`，不要依赖全文索引。
- 搜索框加 250–350 ms debounce；结果区可显示「正在索引新邮件」提示；对刚发送/草稿的条目做本地乐观合并。
- 不承诺 Gmail 式高级语法；首版只暴露 `text`、`subject`、`from`、`to`、`hasAttachment`、日期范围。

## 5. 限制

| 限制 | 值 | 影响 |
|---|---|---|
| `maxSizeUpload` | 50,000,000 bytes | 单附件/上传上限 50 MB |
| `maxSizeAttachmentsPerEmail` | 50,000,000 bytes | 单封邮件附件总量 50 MB |
| `maxSizeRequest` | 10,000,000 bytes | JMAP JSON 请求上限；附件必须走 blob upload，不能 base64 塞 JSON |
| `maxConcurrentUpload` | 4 | 多附件并发上传需限流 |
| `maxConcurrentRequests` | 4 | 每 token 并发请求低；BFF 需队列/批量 |
| `maxCallsInRequest` | 16 | 可批量 `Mailbox/get` + `Quota/get` + `Identity/get` |
| `maxObjectsInGet/Set` | 500 | 批量操作上限 |
| `maxMailboxesPerEmail` | 100 | 标签/多邮箱 |
| `maxMailboxDepth` | 10 | 文件夹层级 |
| `maxDelayedSend` | 2,592,000 s（30 天） | 支持 FUTURERELEASE，但首版可不做定时发送 |
| 全文索引延迟 | 约 2 秒 | 新邮件搜索可能短暂缺失 |
| 发送副本 | 不自动写 Sent | BFF 必须显式移动/复制 |

## 6. BFF 建议

### 6.1 认证与账号解析

```
Hive session cookie
  → account id
  → mail_mailboxes（Hive PG 控制面）取当前账号唯一 active mailbox
  → mailbox.address（如 hiveowner@fde2e.com）
  → Basic username = address + "%" + MAIL_ADMIN_USER
  → Basic password = MAIL_ADMIN_PASSWORD
  → JMAP base = MAIL_ENGINE_URL + "/jmap/"
```

- **不要**把 `accountId`、邮箱地址、master username 暴露给前端；前端只传 Hive 侧 mail id/opaque id。
- 目标地址必须来自控制面；若地址包含 `%`、空白或非 `local@domain` 形态，直接 409/500，不拼 username。
- 无 mailbox / pending / suspended：返回可读 404/409，不调用 JMAP。
- 建议按 mailbox 缓存 session（`accountId`/identityId/quota），TTL 30–60 秒；`no-store` 响应。
- 管理员密码轮换后，master auth 会立即失效；BFF 需在启动/健康检查中验证，并暴露可读的
  `E_MAIL_AUTH`，不能静默 500。

### 6.2 推荐接口映射

| BFF 接口 | JMAP | 说明 |
|---|---|---|
| `GET /api/mail/webmail/session` | 批量 `Mailbox/get` + `Quota/get` + `Identity/get` | 返回地址、配额、角色、能力、pending/suspended |
| `GET /api/mail/webmail/mailboxes` | `Mailbox/get` | 映射 role；返回 total/unread |
| `GET /api/mail/webmail/emails` | `Email/query` → `Email/get` | `mailbox/position/limit/search/thread`；列表只取 header 字段 |
| `GET /api/mail/webmail/emails/{id}` | `Email/get` | `fetchTextBodyValues`/`fetchHTMLBodyValues`；服务端 sanitize |
| `POST /api/mail/webmail/emails/{id}/keywords` | `Email/set` update | 白名单 `$seen`/`$flagged`；校验 id 属于当前 mailbox |
| `POST /api/mail/webmail/emails/{id}/move` | `Email/set` update | `mailboxIds` 目标必须是当前账号的 mailbox |
| `POST /api/mail/webmail/send` | `Email/set` + `EmailSubmission/set` + `Email/set` | 见 6.3 |
| `POST /api/mail/webmail/attachments` | `POST /jmap/upload/{accountId}/` | 流式转发，限制 50 MB |
| `GET /api/mail/webmail/attachments/{blobId}` | `GET /jmap/download/...` | 流式下载；`Content-Disposition`；no-store |
| `GET /api/mail/webmail/events` | `/jmap/eventsource/` | 见 6.4 |

JMAP 请求使用 `using` 白名单：

```json
["urn:ietf:params:jmap:core","urn:ietf:params:jmap:mail","urn:ietf:params:jmap:submission","urn:ietf:params:jmap:quota"]
```

不要代理通用 JMAP：只允许上述方法/字段；`Email/get` 的 `properties` 由 BFF 固定，不接受客户端传入。

### 6.3 发送流程（必须显式写 Sent）

```
1. 校验收件人/主题/正文/附件大小（<= 50 MB）
2. 附件：POST /jmap/upload/{accountId}/ → blobId
3. Email/set create 草稿（mailboxIds=drafts, keywords=$draft, bodyValues/textBody/htmlBody, attachments）
   → emailId
4. EmailSubmission/set create { identityId, emailId, envelope }
   → submissionId
5. 轮询/等待 EmailSubmission/get → undoStatus=final / deliveryStatus
6. Email/set update emailId:
   mailboxIds/{sentId}=true, keywords/$draft=null, keywords/$sent=true
7. 审计：accountId/mailboxId/emailId/submissionId/rcptTo/size/result
```

- 使用幂等键（客户端 `Idempotency-Key` + BFF 表）防止重复发送；重试只允许在**未创建 submission**
  时重发；已创建 submission 后只允许查询状态与补写 Sent。
- 失败映射：收件人非法/附件超限 → 4xx 可读错误；Stalwart 5xx/超时 → 502/504 + 可重试；
  审计记录失败原因（不含正文）。
- 外部投递依赖 Resend 中继；`fde2e.com` 在 Resend 验证完成前，外部地址可能 550。BFF 要把
  `deliveryStatus.smtpReply` 的 5xx 显示为可读失败，不能当作成功。
- `EmailSubmission/set` 的 `onSuccessUpdateEmail` **不要使用**（Stalwart 返回 invalidProperties）。

### 6.4 实时（SSE）

```
浏览器 GET /api/mail/webmail/events
  → BFF 校验 Hive session → mailbox
  → 若该 mailbox 无上游连接：
       GET {MAIL_ENGINE_URL}/jmap/eventsource/?types=Email,Mailbox,EmailSubmission&ping=30
       Authorization: Basic <address%admin>:<admin-password>
  → 解析 event: state / data: StateChange
  → BFF 向该 mailbox 的所有浏览器连接 fanout
```

- 一个 mailbox 只开一条上游 EventSource；多标签页共享，避免每 tab 一条连接。
- 连接建立后先做一次 `Mailbox/get` + `Email/query` 建基线；随后收到 state 再增量。
- 断线重连：保存最后的 `Email` state / `Mailbox` state；重连后：
  - 列表：`Email/queryChanges`（`sinceQueryState`）；或 `Email/changes` + 重新 query。
  - 未读数/配额：`Mailbox/get`（按 state 变化）。
- BFF→浏览器 SSE 每 15–25 秒发心跳；OpenResty 侧必须关闭 proxy buffering、放宽 read timeout。
- `types` 只订阅需要的类型；`closeafter` 不传（保持长连接），`ping=30`。
- 不要用 30 秒轮询作为主通道；轮询只作为 BFF 上游断线时的兜底（建议 10–15 秒，且带退避）。

### 6.5 HTML / 附件安全

- Stalwart 返回 HTML **原样**；BFF 必须服务端 sanitize（白名单标签/属性/URL scheme），
  再交给前端 sandbox iframe（`sandbox` 不含 `allow-scripts`，CSP `default-src 'none'`）。
- 远程图片默认不加载：sanitize 时移除/改写 `img src`、`background-image`、`srcset`；
  用户显式加载时再走 BFF 图片代理（带 referrer policy/no-store）。
- `cid:` inline 图片：BFF 将 `cid:` 重写为 `/api/mail/webmail/attachments/{blobId}`；
  `attachments[]` 中 `disposition=inline` 的不显示为附件 chip，但仍可下载。
- 附件头：`Content-Disposition: attachment; filename*=UTF-8''...`；`X-Content-Type-Options: nosniff`；
  不信任附件 `type`，下载统一 `application/octet-stream` 或白名单预览类型。
- 附件大小前置校验（50 MB），流式上传/下载，不整包进内存；病毒扫描由 Stalwart/边缘补充。
- 响应头：`Cache-Control: no-store`、`Content-Security-Policy`、`Referrer-Policy: no-referrer`。

## 7. 风险与对策

| # | 风险 | 级别 | 对策 |
|---|---|---|---|
| 1 | 管理员密码轮换/Impersonate 权限变更 → master auth 全挂 | 高 | 启动健康检查 + `E_MAIL_AUTH` 可读错误；部署时校验 admin 权限；轮换流程同步重启/刷新 BFF |
| 2 | Session 公网 URL 指向 SnappyMail，误用会 404/打到旧 Webmail | 高 | BFF 只用 `MAIL_ENGINE_URL`；启动时断言 base URL；禁止使用 session URL |
| 3 | `onSuccessUpdateEmail` 不支持 + 不自动写 Sent | 高 | 显式 `Email/set` 移动/复制；幂等键；只重试移动步骤，不重发 |
| 4 | admin token EventSource 不跨账号 | 高 | 强制 master-user token；集成测试必须覆盖 hiveowner 事件；代码审查禁止退回 admin token |
| 5 | HTML 注入/远程图片/钓鱼 | 高 | 服务端 sanitize + iframe sandbox + CSP + 默认禁图 + URL 白名单 |
| 6 | 附件 50 MB/并发 4/请求 10 MB | 中 | 流式代理、限流、客户端前置校验、分片/共享链接提示 |
| 7 | 全文索引延迟约 2 秒 | 中 | `inMailbox` 列表、搜索 debounce、乐观合并、索引中提示 |
| 8 | 上游 EventSource 连接数/内存 | 中 | 每 mailbox 单连接 + fanout；空闲回收；心跳与重连退避 |
| 9 | 并发 4 导致慢 | 中 | 批量 methodCalls、session/identity 缓存、per-mailbox 队列 |
| 10 | 外部投递 Resend 未验证 | 中 | `deliveryStatus.smtpReply` 透出；失败可重试；上线前验证域名 |
| 11 | ID 是短字符串（非 UUID） | 低 | 全部按 opaque string 处理；不解析、不假设长度 |
| 12 | 单实例 Stalwart 160 MB 内存 | 中 | 监控容器内存/5xx；BFF 超时与退避；alpha 期限流 |
| 13 | master username 拼接注入 | 高 | 地址只来自控制面；校验 `local@domain` 且不含 `%`；不接受前端地址 |
| 14 | 搜索结果/未读数与前端状态不一致 | 中 | 以 state + changes 为准；前端做乐观更新时保留回滚 |

## 8. 复现（不含 secret）

```bash
# 1) 读取 admin 凭据并仅在本机 shell 使用
ssh fde2e-cloud 'sudo bash -s' <<'EOF'
set -a; . /opt/fde2e/hive/.env; set +a
AUTH=$(printf '%s' "$MAIL_ADMIN_USER:$MAIL_ADMIN_PASSWORD" | base64)
curl -sS -H "Authorization: Basic $AUTH" http://127.0.0.1:8809/jmap/session | jq .
EOF

# 2) 目标账号 master token（EventSource/读写）
TARGET=hiveowner@fde2e.com
curl -sS -u "$TARGET%$MAIL_ADMIN_USER:$MAIL_ADMIN_PASSWORD" \
  http://127.0.0.1:8809/jmap/session | jq .

# 3) EventSource
curl -sS -N -u "$TARGET%$MAIL_ADMIN_USER:$MAIL_ADMIN_PASSWORD" \
  'http://127.0.0.1:8809/jmap/eventsource/?types=Email,Mailbox&ping=30'
```

> 所有临时账号（`webmailspike*`）已在测试后 `x:Account/set destroy`；复查账号列表仅
> `admin`（`b`）与 `hiveowner`（`g`）。未修改 hiveowner 的邮件数据。
