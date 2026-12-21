# Hive 模型管理 API 契约（Void / Dive 消费指南）

> 变更：`hive-model-manager`（迁移 `0030_model_manager.sql`，`server/internal/httpapi/models*.go`，
> `server/internal/modeldoc/modeldoc.go`）。Hive 是控制面，不参与运行时推理。

## 1. 账号与令牌

- 登录：Hive OIDC（`docs/identity/hive-oidc.md`）或 `hive auth login`（浏览器授权）；
- 机器令牌 scope：`models:read`（列表/详情/sync/WS 订阅）与
  `models:write`（创建/更新/删除/另存/设备 register/select/heartbeat/offline）；
- 浏览器属主会话全权；机器令牌访问 device 范围必须带 `X-Model-Device-Secret`。

## 2. 设备注册与凭据

设备本地生成随机 `deviceSecret`（明文只保存在设备），注册时只上送哈希：

```http
POST /api/models/devices/register
Authorization: Bearer <hive token with models:write>
Content-Type: application/json

{"deviceId":"mac-void-workstation-01","name":"MacBook Pro","platform":"macOS","appVersion":"0.1.0","secretHash":"<sha256 hex>"}
```

- `deviceId` 8–128 位 `A-Za-z0-9._:-`；`secretHash = sha256(deviceSecret)` 64 位小写 hex；
- 同 `deviceId` 再次注册须提交匹配的 `secretHash`，否则 404（不泄露设备存在性）；
- 之后所有 device-scoped 请求带 `X-Model-Device-Secret: <deviceSecret 明文>`；
  服务端只存 `sha256` 并常量时间比对，失败统一 404。

CLI 可代算哈希：`hive models devices register --device-id ... --name ... --platform macOS --secret <明文>`。

## 3. 同步：WS 通知 revision → HTTP 拉快照

推荐主路径（Void 实现）：

1. 连接 `GET /api/models/ws?deviceId=<id>`（`ws://`/`wss://`），请求头带
   `Authorization: Bearer <token>`（需 `models:read`）与 `X-Model-Device-Secret`
   （浏览器会话用 Cookie）。连接后立即收到 `{"type":"revision","revision":N}`，
   之后账号 revision 每次变更推送一条同类消息（只通知，不含配置）；可发
   `{"type":"ping"}` 保活，服务端回 `{"type":"pong"}`。握手失败返回 HTTP 401/403/404。
2. 收到 revision 通知（或重连后）调用：

```http
GET /api/models/devices/<deviceId>/sync?revision=<N>&wait=0
Authorization: Bearer <token with models:read>
X-Model-Device-Secret: <deviceSecret>
```

长轮询兜底：`wait=25`（0–25s）且 `revision` 与账号当前 revision 相等时挂起，
变更后立即返回 `changed=true` 与新 revision；超时返回 `changed=false`。

快照响应（`Cache-Control: no-store`）：

```json
{
  "account": {"id":"...","username":"...","displayName":"..."},
  "revision": 12,
  "changed": true,
  "device": {"deviceId":"...","name":"...","platform":"...","appVersion":"...","online":true,"activeProfileId":"...","lastSeenAt":"...","createdAt":"...","updatedAt":"..."},
  "profiles": [ /* 设备可见配置档（shared + 该设备私有），config.credentials 为掩码 */ ],
  "activeProfile": {
    "id": "...", "name": "...", "scope": "shared", "version": 3,
    "config": {
      "schemaVersion": 2,
      "providers": [{"id":"a6api","name":"A6API","access":{"type":"api-key","ref":"secret:API_KEY"},
        "wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://api.a6api.com/v1"}}}],
      "models": [{"id":"deepseek-v4.1-flash","providerId":"a6api","kind":"text",
        "capabilities":{"input":["text","image"]}}],
      "routes": {"text":"a6api/deepseek-v4.1-flash","vision":"a6api/deepseek-v4.1-flash"},
      "credentials": {"API_KEY":"<明文，仅此处下发>"}
    }
  }
}
```

- `activeProfile` 是明文（含 `credentials`）；`profiles[]` 中 `credentials` 为 `••••••••`；
- 只含 `models:read` 的令牌即可拿明文 `activeProfile`；仅 `models:write` 的令牌无法读列表/sync（403）；
- 设备本地物化：文件权限 0600、日志脱敏；`credentials[NAME]` 替换 provider
  `access.ref = "secret:NAME"`。

## 4. 模型文档 schema（Keel v2 归一）

顶层只允许 `schemaVersion`（必须 2）、`providers[]`、`models[]`、`routes`，未知字段拒绝。

- `providers[].access`：`{"type":"api-key","ref":"secret:<NAME>"}` 或 `{"type":"none"}`
  （`env` 仅允许变量名；字面量密钥/header 携带凭据一律拒绝）。
- `providers[].wire.<kind>`：`type` ∈ `openai-chat-completions|openai-responses|
  anthropic-messages|openai-images|openai-videos|openai-audio-speech|
  openai-audio-transcriptions|openai-realtime|openai-embeddings|cohere-rerank|demo`；
  `baseUrl` 必填（realtime 允许 `ws/wss`）；video wire 必填 `job: async|sync`。
- `models[].kind` 闭集：`text|image|video|realtime|decision|tts|asr|embedding|rerank`；
  provider wire 必须覆盖该 kind；`capabilities` 按 kind 校验字段与范围（与 Keel
  `internal/modelkind` 一致，例如 text 的 `input` 必含 `text`，`input:["text","image"]` 即带视觉文本模型）。
- `routes`：能力路由，键 ∈ `text|vision|image|video|realtime|decision|tts|asr|embedding|rerank`；
  值为已声明模型的 `<providerId>/<modelId>`（视觉路由要求 text 且 `capabilities.input` 含 `image`），
  或外部 `vendor:model` 规格（如 `deepseek:deepseek-v4.1-flash`）。
- V1 极简组合（只有带视觉文本模型）：

```json
{
  "schemaVersion": 2,
  "providers": [{"id":"a6api","access":{"type":"api-key","ref":"secret:API_KEY"},
    "wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://api.a6api.com/v1"}}}],
  "models": [{"id":"deepseek-v4.1-flash","providerId":"a6api","kind":"text",
    "capabilities":{"input":["text","image"],"contextWindow":1000000}}],
  "routes": {"text":"a6api/deepseek-v4.1-flash","vision":"a6api/deepseek-v4.1-flash"}
}
```

应用侧转化管道示例（Void）：`providers[]` → Keel Provider 条目；`models[]` →
Keel 模型条目；`routes` → Bot 路由（planner/image/video/tts/asr…）；图片/视频路由
缺省时由 Void 用 vision 文本模型经 skills/code 模拟。

## 5. 配置档 API

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/models/profiles` | 浏览器：全部；机器不带 `deviceId`：只 shared；带 `deviceId` + secret：shared + 该设备私有 |
| POST | `/api/models/profiles` | 创建 shared 档（`name`、`description`、`config`；响应 `credentials` 掩码） |
| GET | `/api/models/profiles/{id}` | 详情（掩码；device 档对机器需匹配 deviceId + secret） |
| PUT | `/api/models/profiles/{id}` | 更新（`version+1`、revision+1；`credentials` 省略＝保持 / `null`＝清空 / 键 null 或空串＝删除 / 掩码前缀 `•`＝保持 / 新值＝覆盖） |
| DELETE | `/api/models/profiles/{id}` | 删除（设备 `activeProfileId` 置空） |
| POST | `/api/models/profiles/{id}/copy` | `{deviceId,name?}` 另存为该设备私有副本并设为当前档 |
| GET | `/api/models/devices` | 设备列表（在线 60s 窗口、当前档） |
| POST | `/api/models/devices/{deviceId}/active-profile` | `{profileId}` 选档 |
| POST | `/api/models/devices/{deviceId}/heartbeat` | 刷新在线并返回当前 revision |
| POST | `/api/models/devices/{deviceId}/offline` | 标记离线 |
| GET | `/api/models/devices/{deviceId}/sync` | 快照 + 长轮询（见 §3） |
| GET | `/api/models/ws` | WS revision 通知（见 §3；非 OpenAPI 操作路由） |

## 6. 安全边界

- 凭据 AES-256-GCM 加密落库，AAD=`model-profile/<id>`，密钥由 `AUTH_SECRET` HKDF 派生；
- 列表/详情/Web 响应一律掩码；明文只在 `sync.activeProfile.config.credentials`；
- 审计事件 `model.profile.*` / `model.device.*` 只含 profile/device 元数据，不含 config 或凭据；
- 日志不打印凭据；跨账号返回 404；机器令牌伪造 deviceId 一律 404。

## 7. CLI

```bash
hive models profiles list|get|create|update|delete|copy
hive models devices list|register|select-profile|heartbeat|sync|offline
```

`hive models devices sync <deviceId> --device-secret <secret> --revision N --wait 0`。
