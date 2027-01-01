# Hive API 契约（BFF）——D2 垂直切片

> 正本：`server/api/openapi.json`（由 `hive spec emit` 从真实 huma 注册派生，committed；漂移门 `hive spec check`）。
> 本文件解释**为什么这样设计**、已实现端点的请求/响应骨架，以及后续端点的约定；
> 字段级正本始终以 OpenAPI 文档为准。

## 1. BFF 原则（来自 `hive-go-rewrite` design §3）

1. **页面即端点**：工作台要的一屏数据 → `GET /api/overview` 一次返回，而不是让前端并发 N 个 CRUD。
2. **视图模型优于裸资源**：字段可直接渲染（人话标签、相对时间、人话摘要）；原始枚举/id/时间
   放进 `technical` 子对象，前端折叠展示。前端不猜含义（`internal`、`login.ok`、`manual` 都由后端翻译）。
3. **错误即产品**：统一错误体 `{code, message, hint?, action?, technical?}`；错误码枚举单源
   （Go 常量 `internal/apierr/apierr.go` → 自动写入 OpenAPI `Error.code.enum`）；`message` 永远是中文人话，
   `technical` 只放可折叠的技术细节，**绝不含凭据**（校验错误不回显被拒的密码值）。
4. **失败要留痕（fail-closed）**：登录/登出等安全动作与审计**同事务**；审计写不出来 → 业务回滚、
   返回 5xx，绝不允许「审计失败仍 200」。
5. **凭据只哈希**：会话令牌 32B CSPRNG → base64url 明文只出现在 `Set-Cookie`；数据库只存 sha256 hex。
6. **一次性凭据**（后续端点沿用）：创建类操作返回「完成态 + 需要一次性展示的凭据」；
   危险操作在契约层要求显式确认参数（如 `confirm`），由后端强校验。
7. **实时（规划）**：`GET /api/events`（SSE）推送审计/通道状态；断线语义在协议层定义（Last-Event-ID 或游标）。

## 2. 会话与鉴权

| 项 | 约定 |
|---|---|
| Cookie | `hive_session`＝32B 随机令牌（base64url，43 字符）；`Path=/; HttpOnly; SameSite=Lax`；`Secure` 在非 `development` 环境恒开（本机 http 例外，accounts spec 允许） |
| 存储 | `sessions.token_hash`＝sha256(token) 小写 hex；库层 CHECK 拒绝其它形态；明文不落库不入日志 |
| 会话解析 | 中间件按 `hive_session` 查库（join `accounts`）→ 账号快照（含 `status`/`mustChangePassword`）；`/api/auth/me`、`/api/overview` 必需；`/api/auth/logout` 可选（幂等清 Cookie） |
| 封禁 | 存活会话命中封禁账号 → 401 `E_ACCOUNT_BANNED`（登录入口为 403 `E_ACCOUNT_BANNED`） |
| 首登强改密门 | `mustChangePassword=true` 时除 `me`/`logout`（及未实现的 `/api/auth/password`）外一律 403 `E_PASSWORD_CHANGE_REQUIRED` |
| 机器凭据 | `Authorization: Bearer`（PAT）后续切片实现；本切片只支持 Cookie 会话 |

## 3. 统一错误体

```json
{
  "code": "E_VALIDATION",
  "message": "请求参数校验失败",
  "hint": "请检查输入内容后重试",
  "action": "请先修改初始密码",
  "technical": { "details": [ { "message": "expected required property username", "location": "body" } ] }
}
```

| 错误码 | 典型状态 | 语义 |
|---|---|---|
| `E_VALIDATION` | 400/405/408/413/415/422 | 请求形状/参数非法（huma 校验失败走 422） |
| `E_UNAUTHENTICATED` | 401 | 无会话/会话失效 |
| `E_FORBIDDEN` | 403 | 权限不足 |
| `E_PASSWORD_CHANGE_REQUIRED` | 403 | 首登强改密门 |
| `E_INVALID_CREDENTIALS` | 401 | 登录失败（统一文案，不泄露账号是否存在） |
| `E_INITIAL_PASSWORD_EXPIRED` | 403 | 初始密码过期 |
| `E_ACCOUNT_BANNED` | 401/403 | 账号封禁 |
| `E_RATE_LIMITED` | 429 | 限流（登录限流将在后续切片接入） |
| `E_NOT_FOUND` | 404 | 资源不存在 |
| `E_CONFLICT` | 409 | 冲突（唯一约束等） |
| `E_UNAVAILABLE` | 503 | 依赖/连接预算暂不可用（可退避重试） |
| `E_INTERNAL` | 500 | 其它未预期失败 |

约束：`Error` schema 的 `code.enum` 由 `apierr.AllCodes` 派生，`internal/apierr` 测试断言
「OpenAPI enum == Go 目录」，新增错误码只改 Go 常量。

## 4. 已实现端点（D2 垂直切片）

### 4.1 `POST /api/auth/login`

```jsonc
// 请求
{ "identifier": "alice 或 alice@fde2e.com", "password": "<明文，仅出现在请求体>", "loginType": "user | enterprise" }
// 200：Set-Cookie: hive_session=<token>（HttpOnly; SameSite=Lax; Secure）
{
  "account": { /* §4.3 Account 快照 */ },
  "mustChangePassword": false
}
// 401 E_INVALID_CREDENTIALS｜403 E_ACCOUNT_BANNED｜403 E_INITIAL_PASSWORD_EXPIRED
// 422 E_VALIDATION｜500 E_INTERNAL（审计写失败，未建会话）｜503 E_UNAVAILABLE
```

流程：规范 identifier（username 或邮箱）→ 查账号+PHC 密码哈希（不存在时做等价耗时的 dummy 校验，抗枚举）→
argon2id 常量时间校验 → loginType 与账号类型匹配（user=kind=user；enterprise=kind=personal|sub，不匹配统一 401 invalid_credentials 防枚举）→ 封禁/初始密码有效期判定 → **同一事务**写 `sessions` + `login.ok` 审计 → 下发 Cookie。
失败路径写 `login.fail` 审计（`meta.reason`：`invalid_credentials`/`banned`/`initial_password_expired`；封禁与不存在统一 401），
审计写失败则该次请求 5xx（fail-closed）。

### 4.2 `GET /api/auth/me`

```jsonc
{
  "account": { /* §4.3 Account 快照 */ },
  "capabilities": [
    {
      "slug": "chat.basic", "name": "基础对话", "description": "…", "group": "chat",
      "source": "manual", "sourceLabel": "手动授予",
      "expiresAt": "2026-12-01T00:00:00Z",   // 省略＝永久
      "inherited": false,                     // true＝继承自父账号
      "technical": { "slug": "chat.basic", "group": "chat", "source": "manual", "inherited": false }
    }
  ],
  "mustChangePassword": false,
  "sessionAudience": "accounts" // accounts＝账号中心；hive＝Hive 管理端；机器凭据（令牌）为 null
}
```

前端按入口判定：hive 入口会话受众必须是 hive；accounts 入口会话受众必须是 accounts；不匹配视为未登录（跳登录页经统一授权重新换取对应受众会话）。机器凭据会话 `sessionAudience` 为 null。

能力集＝**有效集**（`expires_at IS NULL OR expires_at > now()`）：主账号＝自身；子账号＝自身 ∪ 父账号，
同名 slug 以**未过期的自身行**覆盖父行（自身行已过期则不覆盖，父行继续生效）。

### 4.3 Account 快照（login / me / overview 共用）

```jsonc
{
  "id": "uuid", "username": "alice", "displayName": "Alice",
  "role": "user", "roleLabel": "成员",
  "kind": "personal", "kindLabel": "主账号",
  "status": "active", "statusLabel": "正常",
  "createdVia": "internal", "createdViaLabel": "管理员代开",
  "mustChangePassword": false,
  "initialPasswordExpiresAt": "2026-11-14T00:00:00Z", // 可选
  "createdAt": "2026-11-11T07:00:00Z",
  "parentAccountId": "uuid",                           // 子账号才有
  "technical": { "kind": "personal", "role": "user", "status": "active",
                 "createdVia": "internal", "mustChangePassword": false }
}
```

### 4.4 `POST /api/auth/logout`

```jsonc
// 200（幂等）：Set-Cookie: hive_session=; Max-Age=0 …
{ "ok": true }
// 500 E_INTERNAL（审计写失败，登出未生效）｜503 E_UNAVAILABLE
```

有会话时：同一事务删 `sessions` 行 + 写 `logout` 审计。无/失效会话也返回 200 并清 Cookie。

### 4.5 `GET /api/overview`

```jsonc
{
  "account": { /* Account 快照 */ },
  "summary": { "domainsActive": 2, "tunnelsActive": 1, "tokensActive": 3, "capabilitiesCount": 4 },
  "metrics": [
    { "key": "domains", "label": "域名与发布", "description": "已生效、正在对外提供访问的域名",
      "value": 2, "unit": "个", "href": "/domains" }
    // tunnels / tokens / capabilities 同形
  ],
  "recentActivity": [
    { "id": "123", "type": "login.ok", "typeLabel": "登录成功", "summary": "登录成功",
      "actorName": "alice", "severity": "info", "severityLabel": "常规",
      "occurredAt": "2026-11-11T07:00:00Z", "relativeTime": "5 分钟前",
      "technical": { "id": "123", "type": "login.ok", "severity": "info" } }
  ],
  "technical": { "counts": { /* 与 summary 同值 */ }, "generatedAt": "2026-11-11T07:05:00Z" }
}
```

一次只读事务内聚合：账号摘要、三类资源计数（域名 active / 通道 active 未到期 / 令牌未吊销未过期）、
有效能力数、最近 5 条本人审计（人话摘要由后端生成）。首登强改密账号 → 403 `E_PASSWORD_CHANGE_REQUIRED`。

## 5. 后续端点清单（骨架＝`hive-console-ux-v2` §10；本 change 后续切片实现）

| 端点 | 用途 | 请求 | 响应骨架要点 |
|---|---|---|---|
| `GET /api/audit` | 可读审计流 | `?cursor=&limit=&actor=&type=&since=&until=`；admin 可 `?scope=all` | `{items:[{id,type,typeLabel,summary,actorName,targetLabel,severity,severityLabel,occurredAt,technical:{ip,targetKind,targetId}}],nextCursor}`；游标＝`(created_at,id)` 倒序；只读、不写审计、meta 读侧白名单脱敏 |
| `GET /api/tunnels/{id}/health` | 通道健康 | path id | `{status,lastSeenAt,connections,lastError,technical:{frpsStatus}}`；无数据源字段显式 `null` |
| `GET /api/usage/daily?days=30` | 用量曲线 | days 1–90 | `{days:[{date,domains,tunnels,credentials}],technical:{source}}`；无数据源标注 |
| `GET /api/tokens` | 令牌分页 | `?page=&pageSize=` | `{page,pageSize,total,items:[{id,name,prefix,scopes,scopesLabel,lastUsedAt,expiresAt,revokedAt,technical:{scopes,prefix}}]}`；永不含明文 |
| `POST /api/tokens` | 创建令牌 | `{name,scopes,expiresAt?}` | 201＋**一次性明文** `{token:{plaintext,...},notice:"仅显示一次"}`；同事务审计 `token.create` |
| `DELETE /api/tokens/{id}` | 吊销令牌 | `{confirm:"<token name>"}` | 200 `{ok:true}`；审计 `token.revoke`；confirm 由后端强校验 |
| `GET /api/capabilities/catalog` | 能力字典 | — | `{groups:[{key,label,items:[{slug,name,description}]}],technical:{slugs:[]}}` |
| `PATCH /api/accounts/{id}/role` | 改角色（admin） | `{role:"user"\|"admin"}` | 200＋审计 `authz`/`account.role`（fail-closed）；角色白名单强校验 |
| `GET /api/events`（SSE） | 实时事件 | `Last-Event-ID` 重连 | `event: audit|tunnel|notification`；心跳 `: ping`；session 鉴权同会话；断线指数退避，30s 轮询兜底 |
| `POST /api/auth/password` | 改密 | `{oldPassword,newPassword}` | 200；吊销该账号其它会话＋全部 API 令牌；审计 `password.change`（fail-closed）；仅网页会话 |

命名/返回形态沿用本切片约定：人话字段 + `technical` 子对象 + 统一错误体 + 审计同事务。

## 5.1 零存储通讯（Owner 2026-12-31 裁决）

原则：服务端只做「内存通讯中继 + 积分账本（唯一写库）」。不存商品/订单/联系人/消息/公钥目录/事件日志。
旧架构表（trade_orders / trade_products / trade_intents / trade_account_keys / message_keys /
event_subscriptions / event_log）与旧路由（`/api/chat/trade/*`、`/api/chat/events/*`、
`/api/chat/message-keys*`、`/api/chat/dm/relay`、`/api/chat/dm/online`）已在 `0055_zero_storage_comm.sql`
与后端代码中全部删除（Alpha 零兼容）。

### WebSocket 通道 `GET /api/chat/ws`（内存 hub）

- 连接后首帧 10s 内 `{"type":"hello","token":"<chat bearer>"}`（hello 阶段读上限 64KiB）；
  成功 `{"type":"hello.ok","account":{id,username,displayName}}` 后读上限提升到 6MiB+64KiB；
  失败 close 4001（握手超时/非 hello）/4401（认证失败/外部应用门 401·403）/
  4500（内部错误，客户端应重试而非登出）/4429（连接数超限，先收 `{type:"error",code:"E_CONNECTION_LIMIT"}`）。
- 空闲与读超时：等待消息**头**无超时（空闲 WS 保持连接，不会被服务端关闭）；消息体开始读取后
  施加 60s 体读超时（`HIVE_COMM_BODY_TIMEOUT` 可调；覆盖 6MiB/慢网络约 15s 的 4 倍余量），
  超时关闭连接并释放入向预算槽位；二进制帧排空同样受该体读超时约束。
- 连接与内存帽（进程级，超限拒绝；单进程架构）：每账号 4 条 WS（host 连接计入，host 另限每账号 2 条）、
  4 条 SSE 订阅连接、全局 128 条（WS+SSE）；预认证连接全局 128 / 每 IP 32，超限 HTTP 429；
  入向与出向共享内存上限 25MiB：入向大帧（>64KiB）全进程 2 槽 / 入向预算 20MiB，在分配 payload 前
  扣减（等待 1s 未得 → `E_BUSY`；体读为单 buffer 无额外 ReadAll 副本），出向队列字节每账号 13MiB /
  全局 13MiB（慢消费者丢帧；可同时容纳 6MiB 帧的 WS+SSE 封装）。最坏活跃缓冲：
  6MiB 广播 = 读 6.06 + WS 封装 6.0 + SSE 封装 6.0 = 18.1MiB（释放读后队列 ≤12MiB）；
  6MiB relay = 读 6.06 + 封装 ≤6.0（入队后转计队列）≈ 12.1MiB；host 请求每在飞计 4MiB
  （1MiB 体 + base64/JSON scratch）、host 响应每在飞 ≤4MiB 解码体，均受同一 25MiB 上限约束
  （GOMEMLIMIT=24MiB 软限、容器 48m）。
  大帧（>64KiB）relay/channel.publish 共享容量 1 重路径门（150ms 未得 → `E_BUSY`），
  小帧与 ≤256KiB 的小 host.response 不取门；大 host.response 走独立门 + 每账号 600 帧/分
  （burst 120，超限 `E_RATE_LIMITED`，`"Type"` 大小写不影响限流）；未知 type 帧共享
  relay/channel 限流；channel.publish 封装按实际订阅类型（WS/SSE）计费并在入队后转入队列预算，
  不阻塞 1s。容量注记：REST publish 经 huma 的请求体缓冲在 Go 1.27 下 6.29MiB body 会增长到
  ~8MiB 容量（precheck 按 6MiB+4KiB 扣减，差 ~1.7MiB 属已知未计账余量）；并发两帧 6MiB 读取
  （2 槽全满）期间广播的 WS 封装入队后，SSE 封装可能因 25MiB 共享上限被拒（预算下的降级丢帧：
  `delivered` 反映至少一类订阅者成功，在线集合非空时 `online=true`）；host.response 的
  `headers` 计费按原始 JSON 字节数上界（解码后 map/string 差值受 64KiB 上限约束）。
- `relay`：定向中继（无离线队列），frame 原始字节 ≤6MiB，每账号 600 帧/分（burst 60，与
  `channel.publish` 及未知 type 共用同一账号预算）超限 `{type:"error",code:"E_RATE_LIMITED"}`；目标不存在/非 active/发给本人
  → `relay.result` `{delivered:false,online:false,reason:"E_VALIDATION"}`；对方无连接 → `reason:"OFFLINE"`；
  慢消费者/队列满 → `{delivered:false,online:true,reason:"DROPPED"}`。
- `channel.publish`：帧 `{"v":1,"channel":"<b64url(sha3_256(signPubRaw))>","seq","ts","payload",
  "signPubKey","sig"}`；签名串 `fde2e-channel-v1\n<channel>\n<seq>\n<ts>\n<base64url(sha3_256(utf8(payloadJSON)))>`；
  服务端以 payload 原始字节重算哈希并 ML-DSA-65 验签，校验 channel 派生与 `ts±5min`（溢出安全；
  含裸 CR 的帧 `E_VALIDATION`，保证 SSE 逐字节往返）；验签失败 `E_CHANNEL_SIGNATURE_INVALID`，
  hash/ts 失败 `E_VALIDATION`；成功回 `channel.publish.result`，并投递 WS 订阅连接
  （`{type:"channel.frame",frame}`）与 SSE 订阅连接；限流与 `relay` 共用每账号 600 帧/分 burst 60
  （WS / REST 共用同一账号预算）。订阅按 (连接, channel) 幂等去重，重复退订幂等。
- `channel.subscribe` / `channel.unsubscribe`：订阅/退订（内存，断线即失）。
- `host.register`：把连接登记为该账号 host 连接（每账号 2 条，超限 `E_CONNECTION_LIMIT`）；
  `host.request` / `host.response` 10s 超时 504；响应体 ≤4MiB（超限/帧非法 → 502 `HOST_BAD_RESPONSE`，
  迟到响应丢弃）；host.response 每账号 600 帧/分（burst 120）。
- 频道白名单 settings 由频道主签名在 payload 内发布，服务端不存不强制。

### 频道 REST / SSE（与 WS 共用 hub 与验签）

- `POST /api/chat/channel/{publicKey}`（chat Bearer，body = 完整签名帧）→ 200 `{delivered,online}`；
  路径 publicKey 必须等于 frame.channel 且等于 channel 派生；验签失败 401 `E_CHANNEL_SIGNATURE_INVALID`；
  hash/ts 失败 400 `E_VALIDATION`；帧 >6MiB 413；缺/坏 Bearer（及 banned/mustChangePassword/
  外部应用门拒绝）在读取 body 前即 401/403；nginx `/api/chat/channel/` 与 `/channel/` 关闭
  `proxy_request_buffering`，匿名/超大请求不会被边缘先缓冲；huma 之前预留入向 2 槽/入向预算
  否则 429，任何早退路径（空 body 400、chunked 超限 413、415/422、上传中断）都在 middleware
  退出时归还预算（不泄漏）；每账号限流与 WS `channel.publish` 共用 600 帧/分 burst 60，
  超限 429 `E_RATE_LIMITED`。
- `GET /api/chat/channel/{publicKey}/subscribe`（chat Bearer，SSE）：`event: channel-frame`，
  `data: {"frame":<原帧>}`，无 `id:`、无补发；15s `: keep-alive`。

### 用户子域 HTTP 网关

- Host 后缀匹配 `HOST_GATEWAY_SUFFIX`（默认 `.user.chat.fde2e.com`；本地 E2E `.user.chat.fde2e.localhost`，
  匹配前去掉 `:port`）→ 查 accounts 按 username（只读）：无此账号 404，账号无活跃 host 连接 503 `{"error":"HOST_OFFLINE"}`
  （离线判定先于 body 读取，不缓冲 1MiB）；在飞请求每账号 2 / 全局 4，超限 503 `{"error":"HOST_BUSY"}`；
  10s 超时 504 `{"error":"HOST_TIMEOUT"}`；请求体 ≤1MiB（超限 413），响应体 ≤4MiB（超限 502 `HOST_BAD_RESPONSE`）。
- 转发 headers 去掉 cookie/authorization 与 hop-by-hop 头，保留 content-type/accept/origin；响应原样回写客户端
  headers，但丢弃 Set-Cookie 与 hop-by-hop 头；服务端不下发任何 cookie。
- 网关自身响应与 OPTIONS 预检带 CORS 头（chat 允许来源回显 Origin，否则 `*`）；OPTIONS 直接 204 不转发。
- 网关路径匿名公开数据面，跳过 originGuard 与会话门；nginx user.chat vhost 每 IP 120r/m
  burst 20 + 并发 32，Hive 侧另有上述在飞/连接/入向预算。

### 积分账本 API（唯一写库）

- `GET /api/chat/points/me` → `{account:{id,username,displayName}, points:{balanceCents,usedCents,usageSyncedAt,groupKey,groupName,concurrency}}`；
  `balanceCents` 是**可花费积分余额**（钱包余额），`usedCents`/`usageSyncedAt` 是 Magpie 用量缓存（未绑定
  `balanceCents=0`/`usedCents=0`/`usageSyncedAt=null`）。响应不再含任何剩余字段，也不含任何「上限/cap」字段说明。
- `POST /api/chat/points/refresh` `{}` → 200 与 `points/me` 相同结构；用登录者本人专属 Magpie key 调 `/v1/magpie/me`，
  取 `limits[]` 中 `period=total`（无则首个）的 `cost`（已用）与 `costLeft`（余额）换算为分写入
  `used_cents`/`usage_synced_at` 与 `balance_cents`，并返回同结构 points DTO（聊天消耗会同时降低余额）。
  快照时间在调 Magpie 前取 DB clock，并受 `updated_at < snapshot_at` 与 `usage_synced_at < snapshot_at` 双守卫（并发写路径的新值胜出；
  被守卫跳过时仍重读行返回）；每账号 2 秒内重复请求返回缓存不调上游；Magpie 未配置/无绑定 503、
  上游失败 502 且不改缓存。
- `GET /api/chat/users?q=`（只读 accounts，最多 20 条，q 1..64）→ `{items:[{accountId,username,displayName}],total}`。
- `POST /api/chat/points/transfers` `{toAccountId, amountCents, memo?, kind?:"transfer"|"payment", refId?, idempotencyKey}`
  → 201 `{intent:{...status:"pending",expiresAt}}`；每账号唯一 pending（进程内存，TTL 10 分钟）；同 idempotencyKey 200 返回同一 intent；
  已有 pending 409 `E_TRADE_ACTIVE_PENDING`（details.existingIntentId）。
- `POST /api/chat/points/transfers/{id}/confirm` `{}`（无签名校验）→ 200 `{intent(status:"completed"), points:{balanceCents,usedCents}, ledger:[...]}`；
  仅 from 本人；过期 409 `E_TRADE_INTENT_EXPIRED`；非 pending 409 `E_TRADE_INVALID_STATE`；余额不足（按可花费余额
  `balanceCents` 校验）400 `E_INSUFFICIENT_POINTS`；收款方余额超出单账号最大记账值 409 `E_POINTS_BALANCE_TOO_LARGE`；
  原子 `from.balance_cents -= amount`、`to.balance_cents += amount` + 写两条 `points_ledger`
  （`balance_after_cents` 记录操作后余额，含 memo/refId）+ Magpie limit/off-key 同步（失败回滚）；重复确认 409 不重复扣款。
- `POST /api/chat/points/transfers/{id}/cancel` → 200 `{intent(status:"cancelled")}`。
- `GET /api/chat/points/intents` → `{items:[pending intent...]}`（内存，仅本人，createdAt desc）。
- `GET /api/chat/points/ledger?limit=&cursor=` → `{items:[{id,deltaCents,balanceAfterCents,counterpartyAccountId,counterpartyUsername,reason,refId,memo,createdAt}],total,nextCursor?}`。
- 充值入账执行 `balance_cents += credits`；账本 `balance_after_cents`、充值订单 `credited_balance_after_cents`
  与审计 `balanceAfterCents` 均记录操作后的余额。
- 写路径（转账确认/充值/管理分发/调整绑定）先读 Magpie 网关最新 `costLeft` 作为操作前余额；探针不可用或
  记录无 total limit 时回退本地 `balance_cents`（负值按 0），used 取本地 `used_cents`（负值按 0）。按
  余额 ± 金额 计算新余额，并内部派生下发 Magpie limit = 余额 + used；余额 ≤ 0 时 off-key。
- 调整绑定只改分组/并发（未显式给 `balanceCents`）时 MUST 保留现有余额；分组 `defaultBalanceCents` 只用于
  首次绑定（`/api/chat/key/ensure`）。
- 定时同步不主动 off-key：当 Magpie `costLeft = 0` 时下发 limit 已等于 used（costLeft 0），网关侧继续消费会被
  Magpie 拒绝；同步只刷新 `used_cents`/`balance_cents`/`usage_synced_at`。

### 管理员积分 API

- `/api/apps/points/accounts`：去 key 字段；`/api/apps/points/transactions`：数据源 `points_ledger` join accounts
  （`accountId/accountUsername/accountDisplayName/deltaCents/balanceAfterCents/counterpartyAccountId/counterpartyUsername/reason/refId/memo/createdAt`，
  筛选 q/accountId/reason）；`/api/apps/points/stats`：去 pendingIntents/ordersPaid/ordersDelivered。

## 5.2 账号属性（`/api/me/attributes`）

归属：change `account-attributes`（Owner 2026-12-31 裁决：交易密码 verifier 从 chat 客户端
localStorage 迁到服务端通用账号属性表）。`account.fde2e.com` 是用户信息面，属性 API 挂
accounts 用户自助面；`hive.fde2e.com` 企业管理端不暴露该面。

- 数据表（迁移 `0058_account_attributes.sql`）：`account_attributes(account_id uuid REFERENCES
  accounts(id) ON DELETE CASCADE, key text, value jsonb, created_at, updated_at,
  PRIMARY KEY (account_id, key))`；DB CHECK：`key ^[a-z][a-z0-9_.-]{0,63}$`、
  `octet_length(value::text) <= 4096`。`trade_password` 是第一个属性（通用表，写入端 key
  allowlist 当前仅 `trade_password`）。
- 鉴权：**同时接受** (a) accounts 浏览器 cookie 会话（audience=accounts）与 (b) chat Bearer
  令牌（`chat_sessions`，未撤销未过期）——chat.fde2e.com 没有 accounts cookie，其登录态就是
  chat_sessions 令牌，因此**仅 `/api/me/attributes` 前缀**放行 chat Bearer（其它 `/api/me/*`
  仍只接受 accounts 会话；前缀判定单源 `isAccountAttributesPath`，鉴权/audience/origin/CORS 共用）。
  cookie 优先：有效 cookie 会话胜出；cookie 缺失或**无效**时按无 cookie 回退——先 PAT/CLI 令牌
  （`Authorization`/`x-api-key`），再到 chat Bearer（仅该前缀）。即「无效 cookie + 有效 chat Bearer」
  返回 200 而非 401，这是既有 PAT 回退语义（token 仍须是本人有效 chat_sessions 行，不构成越权）。
  banned → 401；mustChangePassword → 403 `E_PASSWORD_CHANGE_REQUIRED`；
  外部账号 chat Bearer 还过 chat app 门（与 `/api/chat/*` 同口径）；hive-audience cookie → 403
  `E_FORBIDDEN`；PAT/CLI 机器凭据 → 403 `E_FORBIDDEN`（账号属性是浏览器会话面，机器凭据不得代持）。
- CORS/origin：`chat.fde2e.com` 可跨源调用 `/api/me/attributes`——originGuard 接受 chat origins，
  `chatCORSMiddleware` 下发 `Vary: Origin`/`Access-Control-Allow-Origin`（回显允许的 chat origin）
  与 `Allow-Methods: GET, POST, PUT, PATCH, DELETE, OPTIONS`、`Allow-Headers: Accept, Content-Type,
  Authorization, Last-Event-Id`（与 `setChatCORS` 实际值一致，为 chat 面通用全集），OPTIONS 预检 204
  且不要求登录。
- 入口路径门：`/api/*` 请求路径含编码斜杠 `%2f`/`%5c`（大小写）或 `..` 段（含 `%2e%2e`、双编码
  `%252e%252e`）在最早中间件层（requestMeta 之后、originGuard 之前）返回 400 `E_VALIDATION`；
  `/api/apps/skills/skills/{name}` 的 `%2F` 单段技能名是唯一例外（点段与 `%5c` 仍拒）。
- 端点（OperationID）：
  - `GET /api/me/attributes`（`me-attributes-list`）→ `{items:[{key,value,updatedAt}]}`，仅本人，
    按 key 排序，`Cache-Control: no-store`。
  - `GET /api/me/attributes/{key}`（`me-attribute-get`）→ `{key,value,updatedAt}`；未设置 404
    `E_NOT_FOUND`；key 不在 allowlist 400 `E_VALIDATION`。
  - `PUT /api/me/attributes/{key}`（`me-attribute-put`）body `{value:<json>}`（`MaxBodyBytes: 8192`，
    超限 413）→ 校验 key allowlist + value shape → upsert → 200 `{key,value,updatedAt}`；
    同事务写审计 `account_attribute.set`。
  - `DELETE /api/me/attributes/{key}`（`me-attribute-delete`）幂等 → 200 `{ok:true,deleted:bool}`
    （不存在 `deleted:false`）；写审计 `account_attribute.delete`。
- `trade_password` value shape（客户端算出的 PBKDF2 verifier，**绝不存明文/KEK**）：
  `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"fde2e-trade-verifier-v1:<accountId>","hash":"<base64url(32B) 43 chars>"}`。
  服务端 MUST 校验：`v==1`；`alg=="PBKDF2-HMAC-SHA256"`；`iterations` 为整数且 100000..2000000
  （建议 600000，非整数/字符串/指数均拒绝）；`salt` MUST 严格等于
  `"fde2e-trade-verifier-v1:" + 当前 accountId`（绑定账号防跨账号复制）；`hash` 为 43 字符
  **规范** base64url（无 padding、无 `+/`、解码后 32 字节且重编码相等，非规范尾比特拒绝）；
  不得含未知字段；序列化后 ≤4096 字节。
  任何不符 → 400 `E_VALIDATION` 且 `technical.details[].location` 指向 `body.value.*`；被拒绝的
  请求不落库。客户端本地校验不变：服务端只保存/下发 verifier，确认交易时客户端本地 verify 后调
  confirm；`/api/chat/points/transfers/{id}/confirm` 接口无改动。
- 审计：`account_attribute.set` / `account_attribute.delete`（`audit_events` 无 event_type 白名单
  CHECK），meta 只含 `attributeKey`/`valueBytes`/`deleted`，**绝不记录 value/hash**；审计与业务
  写同事务（失败回滚）。
- CLI 元数据：4 个 OperationID 均为 browser-only（reason：账号属性是 account.fde2e.com 用户端
  个人数据面，含 chat 交易密码 verifier；CLI 机器凭据不得代持或读取交易密码校验材料）。


## 5.3 应用中心管理面（`/api/admin/center/*`，change feat-hive-center-management）

- center.fde2e.com 仍是主仓 `apps-catalog` 的 CI 静态产物；Hive 只做管理面 BFF 并写**增量静态包**
  （`api/v1/app-public/<key>.json` + `index.json`、`icons/<key>/<size>.png` +
  `icons/<sha256>/<size>.png`、合并 `icons/index.json`），由 center 既有 nginx `/api/` 与 `/icons/`
  名称/哈希路由直接服务。
- 配置：`CENTER_ORIGIN`（默认 `https://center.fde2e.com`，bare origin，非 development 必须 https）；
  `CENTER_PUBLISH_DIR`（可选，已存在且可写的绝对路径目录；为空 = 只读管理，发布 503
  `E_CENTER_PUBLISH_UNCONFIGURED`；不可写时列表 `publishConfigured:false`）。
- 7 个端点（全部 `requireAdminConsole`，browser-only CLI 投影）：
  `GET /api/admin/center/apps`、`GET /api/admin/center/icons`、`PUT /api/admin/center/apps/{key}`、
  `POST /api/admin/center/apps/{key}/publish`、`POST /api/admin/center/icons/{key}`、
  `POST /api/admin/center/icons/{key}/publish`、`GET /api/admin/center/icons/{key}/preview`。
- 图标管线预算（48 MiB api 容器 + `GOMEMLIMIT=24MiB` + `GOGC=50`，change 复核 P1-1 第三轮实测）：
  上传接受**非隔行 8-bit PNG** 正方形 512..1536 px、≤8 MiB；16-bit（DecodeConfig 的 RGBA64/
  NRGBA64/Gray16 模型）与 Adam7 隔行在解码前拒绝（400 `E_VALIDATION`，提示导出 8-bit）。
  解码上界：PNG 块按规范长度上限分配（IHDR 13、PLTE ≤768、tRNS ≤256），ancillary/未知块用固定
  32 KiB 缓冲流式丢弃，绝不按块头声明的 length 分配（44 字节 tEXt length=2 GiB 攻击输入 400 且
  无大分配）。
  内存路径：上传中间件把请求体**流式落盘**到临时文件（页缓存，不在 Go 堆；≤8 MiB → 413
  `E_CENTER_ICON_TOO_LARGE`，60s 读截止 → 408 `E_CENTER_ICON_TIMEOUT`）；`ProcessIconFile` 从该文件
  按行流式解码（>1024 母图解码时盒式滤波到 1024 基图，不分配 1536² RGBA）、只保留 128px 预览、
  母图按 1 MiB 分块写入 `center_icons.master_png`（`UpsertCenterIconMeta` + `AppendCenterIconMaster`）。
  发布 `PublishIconReader` 以 1 MiB SQL 分块（`GetCenterIconMasterLength`/`GetCenterIconMasterChunk`）
  把母图流式读出（`GetCenterIconMeta` 元数据不含母图）→ 再落盘临时文件 → 按行解码 → 每档 PNG
  **直接编码到目标临时文件**同时流式过滤哈希（`pngFilterHashWriter`，不物化整档 PNG 字节）→
  哈希路由/名称路由硬链接落位；heal 只改派生列（`UpdateCenterIconDerived`），不重读/复制母图；
  重活段 `withLowGC`（GOGC 降到 20，结束后恢复）并在上传/发布收尾 `runtime.GC()+debug.FreeOSMemory()`
  把页归还 OS。
  实测（48m 容器、arm64、`hive serve`、`GOMEMLIMIT=24MiB GOGC=50`；cgroup `memory.peak` 含 anon+
  文件页，anon 采样 10ms；`memory.events max/oom=0`）：
  - 同容器同进程 **upload(7.08 MiB 1536² 8-bit 噪声)→立即 publish** 10/10 通过（200/200），
    `memory.events` max=0 oom=0、OOMKilled=false；`memory.peak` 38.1–42.5 MB（fresh 容器 10 次），
    10ms 采样 anon 峰值 26.6–28.5 MB（idle ~19–20 MB）；同进程连续 5 轮 upload→publish 后
    anon 回到 18.0–18.8 MB、`memory.peak` 38.1 MB、max=0；
  - upload→5s→publish 3/3（memPeak 38.7–39.8 MB，max=0）；publish-only 4/4（36.4–41.5 MB，max=0）；
  - 1536² 16-bit 8.1 MiB → 400（memPeak 27.5–27.6 MB，无 OOM）；1536² 8-bit 真实母图 2.75 MiB
    upload→publish 2/2（32.8–35.0 MB）；8.38 MB 8-bit 上界母图 upload→publish 3/3（40.4–41.0 MB）；
  - 回归测试 `TestIconUploadThenPublishMemoryPeakWorstCase`（1ms 采样 HeapAlloc 峰值；同进程
    ProcessIconFile→PublishIconReader 实测 7–8 MiB，预算 16 MiB；旧「保留整档阶梯」实现实测
    18–20 MiB 超预算 → 该断言能抓住回归）。
  并发预算：**capacity-1 门**（`api.centerIconGate`，上传在读体前占门、发布在流式派生时占门，占用
  时 429 `E_RATE_LIMITED` + `Retry-After: 1`，等待上限 2s）；每管理员上传 20 次/分（burst 10）、
  发布 30 次/分（burst 10）；8 MiB 请求体硬上限；60s 读截止。上传中间件在 huma 读体前完成：
  管理员浏览器会话门（self-service PAT 403）、限流、仅 `Content-Type: image/png`。校验在 handler
  用 400 `E_VALIDATION`（含 NUL/非 UTF-8）。
- **图标哈希命名空间**（复核 P1-2）：Go 派生（box 降采样 + Go PNG 编码）与主仓 CI（sips +
  canonicalizePng）字节不同，`sha256` 为 **Hive 命名空间**（`hive-local-v1`，`icons/index.json` 条目
  带 `"namespace":"hive-local-v1"`）；已在中心 CI 生成图标的 key（`icons/index.json` 无 namespace 或
  在 manifest catalog 中）拒绝覆盖 → 409 `E_CENTER_ICON_OWNED_BY_CI`，须到主仓 apps-catalog 更新。
  `icons/index.json` 已存在但不可解析时 fail-closed（不覆盖），进程内 mutex 串行化读-改-写。
- 迁移 `0060_center_registry.sql`：`center_apps` / `center_icons`（母图 512..1536 正方形 CHECK）。
- 审计：`center.app.update` / `center.app.publish` / `center.icon.update` / `center.icon.publish`
  （写操作与审计同事务；静态包先写、DB 标与审计后写，审计失败 rolled-back 无「已发布」标）。

## 6. 契约单源与漂移门

- **单一信源＝Go 代码**（huma 注册 + struct 标签）；`server/api/openapi.json` 是**导出产物**（committed）。
- `cd server && go run ./cmd/hive spec emit` 重生成；`go run ./cmd/hive spec check` 比对（零差异 exit 0，
  差异时指出首个不一致行）。CI/本地门禁必须包含 `spec check`。
- 与 Node 旧契约的关系：`openapi/hive.openapi.json`（8k 行）是生产 Node 服务的契约，**仍在运行**；
  两套 spec 并存但不同名不同位置。切换进度以本 change `tasks.md` 的 C 段为准；切换完成后
  Go 契约成为唯一正本，CLI/前端改为消费 `server/api/openapi.json`，旧文件随 Node 删除。
- 生成物零手改：sqlc 生成物（`internal/db/sqlcgen/`）与 OpenAPI 导出物都不得手改；
  查询改 `.sql`、契约改 Go 注册，然后重新生成。
