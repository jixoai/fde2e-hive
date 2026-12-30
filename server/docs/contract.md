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
  "mustChangePassword": false
}
```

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

## 5.1 抗量子 E2EE 与临时 DM 中继（change `chat-contacts-e2ee-messaging`）

算法族：**ML-KEM-768**（FIPS 203，encapsulation key 1184B / ciphertext 1088B）+
**ML-DSA-65**（FIPS 204，public key 1952B / signature 3309B）+ **SHA3-256** +
**HKDF-SHA3-256** + **AES-256-GCM**。所有公钥/签名/密文跨 HTTP 边界一律 **base64url 无 padding**。
算法标识：`MLKEM768-MLDSA65-SHA3-AES256GCM`；指纹
`keyFingerprint = base64url(sha3-256(kemRaw || signRaw))[:16]`（22 字符）。
旧 P-256 实现已移除（Alpha 零兼容）；迁移 `0051` 重建 `trade_account_keys` 并放宽
`trade_products.public_key_enc` CHECK，清除旧商品/订单/pending 意图，保留积分余额与既有账本。

### 交易协议 v2（破坏性升级）

- 信封（`buyerInputCipher` / `deliveryCipher` / 任意 trade 密文，≤64KB）：
  `{v:2, alg:"MLKEM768-HKDF-SHA3-AES256GCM", kemCt:<1088B b64u>, iv:<12B b64u>, ct:<AES-GCM ct+tag b64u>}`；
  AAD 与 KDF info 均为 `fde2e-trade-envelope-v2`；
  `HKDF-SHA3-256(secret=sharedSecret, salt=kemCt||recipientKemPub, info, 32)` → KEK（AES-256-GCM）。
- 确认规范串：`fde2e-trade-confirm-v2\n<intentId>\n<kind>\n<fromAccountId>\n<toAccountId>\n<amountCents>\n<confirmNonce>`；
  签名 = ML-DSA-65 对规范串 UTF-8 字节的 3309 字节签名（noble `extraEntropy:false` 确定性；Go 验证同时接受随机化签名）。
- 轮换规范串：`fde2e-trade-rotate-v2\n<accountId>\n<newPublicKeyEnc>\n<newPublicKeySign>`，用旧 ML-DSA-65 sign 公钥验证。
- 服务端只校验形状：公钥长度 + `mlkem.NewEncapsulationKey768` / `mldsa.NewPublicKey(MLDSA65)` 可解析；
  不解密、不验签正文（确认/轮换签名除外）。

### 消息公钥目录

- `POST /api/chat/message-keys`（chat Bearer）：`{kemPublicKey, signPublicKey, keyFingerprint}`；
  校验 1184B/1952B 公钥与指纹一致；首次 201 `created=true`，相同公钥幂等 200 `created=false`，
  不同 409 `E_MESSAGE_KEY_EXISTS`，非法 400 `E_VALIDATION`。
- `PUT /api/chat/message-keys`：同 body 直接覆盖/轮换本人公钥（首次也创建 201；已存在 200 `created=false`；
  身份由 chat Bearer 会话保证，无旧钥签名要求）。
- `GET /api/chat/message-keys/{accountId}`：返回 `{accountId, username, displayName, kemPublicKey,
  signPublicKey, keyFingerprint, algorithm, updatedAt}`；未注册/不存在 404 `E_KEY_NOT_REGISTERED`。

### 临时 DM 中继（服务端不存储）

- `POST /api/chat/dm/relay`（chat Bearer，body 上限 6MiB+64KiB）：`{toAccountId, frame}`，`frame` 为客户端 JSON 对象
  （原始字节 ≤6MiB，不做空白压缩；内层字段完全不解释）；`fromAccountId` 由服务端从会话取，不可伪造；不得发给本人。
  顶层只允许 `toAccountId` / `frame` 两个键（不得重复、无额外字段；额外字段 422 `E_VALIDATION` 且错误消息固定、不回显未知字段名）；
  `Content-Type` 缺失按 `application/json` 处理，非 `application/json`（或 `+json`）415；
  `null` / 非对象 body 422；缺失/非对象/非法 JSON `frame` 422 `E_VALIDATION`；`frame` 原始字节 >6MiB 400 `E_VALIDATION`；
  `frame` 行数（CR/LF/CRLF 计一行）>1024 行 400 `E_VALIDATION`（限制 SSE 多行 `data:` 的 wire 放大）；
  body >6MiB+64KiB 413（huma `readBody` 读上限，解析前拒绝）。
  仅当目标账号有活跃 SSE 连接（`GET /api/chat/events/stream`）时通过内存 hub 直投，**不写 event_log、不落任何表**；
  返回 200 `{delivered, online, relaySeq?, reason?}`：至少一条连接接受 `{delivered:true,online:true,relaySeq}`，
  目标离线 `{delivered:false,online:false,reason:"OFFLINE"}`，连接队列/字节预算满/瞬间断开
  `{delivered:false,online:true,reason:"DROPPED"}`（均不排队、不存储）。
  多连接 fan-out 为逐连接尽力投递：`delivered:true` 表示 ≥1 条连接已入队（个别慢/满/字节预算不足连接可被该连接丢弃，属部分投递）；
  relay 排队字节按每条成功入队连接各计一份（每连接写阻塞期间各自持有写入缓冲，见下）。
  匿名请求即使带超限 body 也先 401（鉴权/限流/并发门都在 body 读取之前）。
  每账号 600 帧/分（burst 60）超限 429 `E_RATE_LIMITED` + `Retry-After`，配额在 body 读取/schema 校验前扣除（无效/超限请求同样计数）；
  同一时刻仅处理 1 个 relay 请求（其余 429 + `Retry-After: 1`）。
  内存预算（API 容器 GOMEMLIMIT=24MiB / mem_limit 48m）：入站 body 不做 map[string]any 全量解码（`SkipValidateBody` +
  `RawBody` 零拷贝，frame 原始字节透传，不执行 `json.Compact` 整份复制）；封装后实际字节（6MiB frame 实测外壳 136B，
  上限按 6MiB+512B 计）按**每条成功入队连接各计一份**（每条 SSE 连接在写阻塞期间持有自己的已序列化写入缓冲）计入：
  每连接排队/写阻塞 ≤2×最大帧、每目标账号排队 ≤2×最大帧、进程全局排队 ≤2×最大帧、
  每目标在途 ≤2×最大帧、全局在途 ≤2×最大帧；因此一帧最大 frame 同时最多投递给 2 条阻塞连接，其余连接被该连接丢弃；
  排队字节在 SSE writer 写完该帧后才释放；每账号最多 4 条、进程最多 128 条 SSE 连接（超限 429 `E_RATE_LIMITED` + `Retry-After: 1`）。
  持久 `trade-event` 队列与 relay 队列独立，relay 饱和不会挤占/丢弃 `trade-event` 帧：trade-event 字节预算为
  每连接 ≤8MiB、每账号 ≤4MiB（慢账号只占全局 16MiB 的四分之一份额，两个慢账号也无法耗尽全局）、进程全局 ≤16MiB，
  同一共享事件 payload 按每账号/每进程只计一份；超出额度时该连接/账号帧被实时丢弃（事件仍在 event_log，重连可按 seq 补发）。
  持久 `trade-event` 帧保持基线 HTML 转义（SSE wire 为 `\u003c` 等）。
- SSE 帧（独立事件名 `event: dm-relay`，与 `trade-event` 分离）：
  **不输出 SSE `id:` 行**（浏览器 EventSource 会把任意 id 记为 lastEventId；客户端也不得把 `data.seq` 写入
  `lastEventId/lastSeq`，`seq` 为进程内临时值 `1_000_000_000+n`，不持久、不跨重连），
  `data: {"seq":<relaySeq>,"topic":"dm","subid":"","from":"dm:<senderAccountId>","data":{"type":"dm.relay","fromAccountId","toAccountId","frame":<客户端帧>},"createdAt"}`。
  客户端 frame 原始字节按原样透传（`<`/`>`/`&`/U+2028/U+2029 均不重编码、不膨胀；byte-exact）。
  frame 若含 JSON 空白换行（pretty-print），SSE 输出把 payload 按换行拆成多条 `data: ` 行（每行前缀 `data: `，
  符合 SSE §9.2.6；客户端按规范以 LF 拼回 `data`，JSON 语义不变、字节边界为 LF）。
- `/api/chat/events/stream` 的 `Last-Event-Id`/`?since=` 若超过当前 `event_log` 最大 seq，会被钳制到当前最大 seq，
  因此即使旧客户端带着被污染的 relaySeq 重连，也仍能收到真实 `trade-event`。
- `GET /api/chat/dm/online?accountId=<uuid>`：返回 `{accountId, online}`（基于活跃 SSE 连接；非法 400，账号不存在 404）。

## 6. 契约单源与漂移门

- **单一信源＝Go 代码**（huma 注册 + struct 标签）；`server/api/openapi.json` 是**导出产物**（committed）。
- `cd server && go run ./cmd/hive spec emit` 重生成；`go run ./cmd/hive spec check` 比对（零差异 exit 0，
  差异时指出首个不一致行）。CI/本地门禁必须包含 `spec check`。
- 与 Node 旧契约的关系：`openapi/hive.openapi.json`（8k 行）是生产 Node 服务的契约，**仍在运行**；
  两套 spec 并存但不同名不同位置。切换进度以本 change `tasks.md` 的 C 段为准；切换完成后
  Go 契约成为唯一正本，CLI/前端改为消费 `server/api/openapi.json`，旧文件随 Node 删除。
- 生成物零手改：sqlc 生成物（`internal/db/sqlcgen/`）与 OpenAPI 导出物都不得手改；
  查询改 `.sql`、契约改 Go 注册，然后重新生成。
