# Design: hive-model-manager

## 1. 模型文档（Keel v2 对齐）

存储的 `config`（非敏感）形如：

```json
{
  "schemaVersion": 2,
  "providers": [
    {
      "id": "a6api",
      "name": "A6API",
      "access": {"type": "api-key", "ref": "secret:A6API_KEY"},
      "wire": {
        "text": {"type": "openai-chat-completions", "baseUrl": "https://api.a6api.com/v1"},
        "image": {"type": "openai-images", "baseUrl": "https://api.a6api.com/v1"},
        "video": {"type": "openai-videos", "baseUrl": "https://api.a6api.com/v1", "job": "async"}
      }
    }
  ],
  "models": [
    {
      "id": "deepseek-v4.1-flash",
      "providerId": "a6api",
      "kind": "text",
      "capabilities": {"input": ["text", "image"], "contextWindow": 1000000}
    }
  ],
  "routes": {"text": "a6api/deepseek-v4.1-flash", "vision": "a6api/deepseek-v4.1-flash"}
}
```

- 顶层只允许 `schemaVersion`、`providers`、`models`、`routes`；未知字段拒绝。
- `kind` 闭集：`text|image|video|realtime|decision|tts|asr|embedding|rerank`，校验
  规则对齐 Keel `internal/modelkind`（wire 类型、模态、范围、唯一性、header 禁带凭据）。
- `routes` 语义为「能力路由」：值可为已声明模型的 `providerId/modelId`，或外部
  `vendor:model` 规格（兼容模型字段的 `vendor:model` 写法）；已声明 provider 前缀
  必须解析到已声明且 kind 兼容的模型（`vision` 要求 text 且 input 含 image）。
- `credentials`（敏感）不在存储 config 内：请求/响应 config 携带 `credentials` 字段
  供写入与掩码展示；入库时拆分并 AES-256-GCM 加密，AAD=`model-profile/<id>`。
  生命周期与 Dive api_keys 一致：省略＝保持；`null`＝清空；键值为 `null`/空串＝删除；
  以 `•` 开头＝保持；新值＝覆盖。`access.ref=secret:<NAME>` 必须命中有效凭据表。

## 2. 数据表（0030）

- `model_profiles`：与 `dive_profiles` 同构（id/account_id/name/description/scope/
  device_id/config/secrets_sealed/version/timestamps），但 config 是 Keel 归一模型文档。
- `model_devices`：`secret_hash NOT NULL`（零兼容：注册即要求 `secretHash`），
  `X-Model-Device-Secret` 常量时间比对；失败统一 404。
- `model_account_states`：账号 revision，任何配置/选档变更 +1。

## 3. 同步协议

- `GET /api/models/devices/{deviceId}/sync?revision=N&wait=25`：revision 未变且
  wait>0 时长轮询挂起；变更后立即返回 `changed=true` 与新 revision。`activeProfile`
  含明文 `credentials`，`profiles[]` 掩码。
- `GET /api/models/ws?deviceId=...`（非 huma 路由）：请求头携带
  `Authorization: Bearer <hive token>`（需 `models:read`）与
  `X-Model-Device-Secret`；连接后服务端推送 `{"type":"revision","revision":N}`，
  账号 revision 变更时再次推送；客户端收到后调用 sync 拉取。WS 只做通知，不下发配置。
- 长轮询保留为兼容兜底；WS 与长轮询共用进程内 notifier。

## 4. 权限与隔离

- token 白名单新增 `models:read` / `models:write`；浏览器属主会话直通。
- 跨账号/跨设备隔离同 Dive：`device` 档仅绑定设备可见；同账号机器令牌伪造
  deviceId（无/错/别的设备 secret）一律 404；机器 list 不带 deviceId 只见 shared。
- 审计只写 profile/device 元数据，不含 config 或凭据。日志不打印密钥。

## 5. Web 控制台 `/apps/models`

- 应用组入口，无需额外能力位（与 Dive 控制台一致）。
- 配置档表单：V1 快速路径（provider 卡：id/名称/baseUrl/wire 协议/API Key/文本模型
  + 视觉勾选/可选图片、视频、TTS、ASR 模型）+ 能力路由下拉；编辑保留原 config 未知
  字段与额外能力字段。
- 设备页：在线状态、当前模型组合、切换配置档；配置档卡支持另存设备私有副本。
