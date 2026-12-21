# Design: token-api-service

## 领域模型

```
token_api_templates (id, account_id, name, body JSON text, params jsonb[], version)
  ▲ template_id (ON DELETE RESTRICT)
token_api_codes (id, account_id, name, code_hash UNIQUE, code_sealed, status,
                 max_devices DEFAULT 3, params jsonb, secrets_sealed, applied_at)
  │ code_id (CASCADE)
token_api_devices (code_id, device_id, name, platform, app_version,
                   secret_hash, last_seen_at)
```

- `code_hash = sha256(NORMALIZED_CODE)`（trim + upper）；`code_sealed` 为
  `endpointcrypto.Encrypt`（AAD `token-api-code/<id>`），支持属主 reveal 与掩码展示。
- 模板参数：扫描 body 中 `{{name}}`（`[A-Za-z_][A-Za-z0-9_.-]*`）按首次出现顺序
  生成字段；`params` 元数据补充 label/description/placeholder/secret，缺省
  `secret = /key|secret|token|password/i`。应用时 secret 参数进 `secrets_sealed`
  （AAD `token-api-code/<id>`），非 secret 进 `params` jsonb。
- 解析配置 = body 字符串替换占位符 → JSON object；顶层 `apiKey` 用于 Magpie 用量查询；
  `routes` / `listen` / `injectHeaders` 供 reply9842-rs 客户端使用。模板保存校验 body
  是 JSON object 且 `routes` 为非空数组（每项 id/server 字符串）。

## 访问控制

- 浏览器会话：账号属主可管理自己的模板/授权码；admin 可 `all=1` 列表并跨账号管理。
- PAT：read 操作要求 `tokenapi:read`，写操作要求 `tokenapi:write`（加入
  `tokenScopeOrder`，控制台 scope 字典同步）。
- 设备凭据：客户端生成 `deviceId` + `deviceSecret`，服务端仅存 sha256；首帧 `hello`
  常量时间比对；不存在则以 `(code_id, device_id)` 绑定，绑定数达 `max_devices` 拒绝
  （`device_limit`）。

## WebSocket 协议（JSON 文本帧）

连接：`GET /api/token-api/ws`（原生 WS upgrade，不经过 huma session 中间件，首帧自证）。

客户端 → 服务端：
- `{"type":"hello","code":"TK-...","deviceId":"...","deviceSecret":"...","name":"...","platform":"...","appVersion":"..."}`
- `{"type":"ping"}`
- `{"type":"usage.query","id":"<n>","params":{"period":"24h","offset":0,"limit":100,...}}`

服务端 → 客户端：
- `{"type":"welcome","data":{"code":{"id","name"},"device":{...},"seats":{"maxDevices","used","devices":[...]},"config":{...}|null,"template":{"id","name","version"}|null}}`
- `{"type":"seats","data":{...}}`
- `{"type":"config","data":{"config":{...}|null,"template":{...}|null}}`
- `{"type":"usage.result","id":"...","data":{<Magpie JSON>}}` / `{"type":"usage.error","id":"...","error":{"code","message"}}`
- `{"type":"service.result","id":"...","data":{<Magpie /v1/magpie/me JSON>}}` / `{"type":"service.error","id":"...","error":{"code","message"}}`（`service.query` 响应；代理模型/额度/用量）
- `{"type":"error","error":{"code","message"}}`（随后关闭）
- `{"type":"revoked"}` / `{"type":"unbound"}`（随后关闭 4001 / 4003）
- `{"type":"pong"}`

约束：
- 首帧超时 10s；心跳超时 45s；单帧 ≤ 1 MiB（`SetReadLimit`）。
- 每个会话有独立写队列（容量 32）与单写者 goroutine；广播不阻塞读循环。
- 授权码注销/删除、设备解绑、席位修改、模板变更/应用、模板更新都会触发广播或断开。
- `onlineCount` 从内存 hub 的活跃连接计算；`last_seen_at` 在 hello/ping/usage 更新。

## Magpie 用量代理

- 环境：`MAGPIE_WEB_URL`（默认 `https://magpie.aiweb.xin`）、`MAGPIE_WEB_KEY`。
- 登录：`GET /?k=<webKey>`（cookie jar 保存会话；401 时重新登录一次）。
- 解析 API-KEY：`GET /api/caller-keys`，`keys[].masked` 形如 `sk-magpie-key-…e5a63e`；
  按前缀/后缀匹配，唯一命中得到 `callerKeyId`，否则返回 404/409 可读错误；结果按
  `sha256(apiKey)` 缓存 60s。
- 查询：`GET /api/usage/requests?callerKey=<id>&period=...&offset=...&limit=...`（仅转发
  白名单筛选参数）；返回 JSON 保持 Magpie 顶层字段结构；为防泄露，`callerKeys` 数组与
  `by.callerKey` 数组只保留命中的 `callerKeyId` 项。
- `POST /api/token-api/magpie/usage`（Hive 认证，请求体 `{apiKey, period, offset, limit,
  ...}`）与 WS `usage.query`（用授权码模板解析出的 `apiKey`）共用同一 Magpie 客户端。
- 未配置 `MAGPIE_WEB_KEY` 时返回 503 `E_APP_NOT_CONFIGURED`。

## 失败与边界

- 授权码无效/格式错：WS `error.code = invalid_code`；已注销：`code_revoked`；
  设备 secret 不匹配：`invalid_device_secret`（不泄露设备是否存在）；
  席位已满：`device_limit`。
- 模板应用校验：缺参数逐项报错（不写入任何行）；占位符残留视为 400。
- 模板删除被绑定中：409；授权码删除/注销后 WS 立即断开。
- 审计：`token-api.code.create/revoke/restore/delete/reveal/unbind`,
  `token-api.template.apply/update/delete`（只记元数据，不记授权码明文/参数值）。

## 服务信息代理（2026-12-21 第四轮）

- `magpie.Client.Me(ctx, apiKey)`：`GET {baseURL}/v1/magpie/me`，`Authorization: Bearer <apiKey>`，
  不依赖 Web 登录 cookie；401/403 → `ErrInvalidAPIKey`；响应原样解析为 `map[string]json.RawMessage`。
- REST `POST /api/token-api/magpie/me`（`tokenapi:read`）：非管理员需校验 apiKey 属于本账号授权码
  （复用 `tokenAPIAccountHasUsageKey`）；返回原 JSON，Cache-Control no-store；上游错误体不回显。
- WS `service.query`（带 id）：解析授权码 `tokenAPICodeUsageKey` → `tokenAPIMagpieMe`；
  成功 `service.result`，失败 `service.error`（`api_key_missing`/`~rate_limited`/`E_*`）。
- `usage.subscribe` 的 stop/wake 通道保持不变；`usage.unsubscribe` 停止定时循环，
  客户端按需订阅即依赖此机制避免后台空转。
