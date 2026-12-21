# Proposal: hive-model-manager

## Why

Owner V1 方向（2026-12-18/21）：Dive 的远程配置是 app 专属字段，Void 需要一套
独立、可复用的模型控制面。Hive 作为控制面（不是运行时）承载账号、设备与模型组合：

- 只配置带视觉的文本模型即可起步，用文本模型经 skills/code 模拟图片/视频生成；
- 模型管理 schema 对齐 Keel Provider 体系（provider 端点 / 凭据引用 / 模型 ID /
  能力标签 / 能力路由），不包含任何 app 专属字段；同一份组合可同时喂给 Dive、Void；
- 同步采用 WS 订阅 revision → HTTP 拉取快照（长轮询保留为兼容兜底）；
- Void 仅物化配置（Keel Provider 条目 + Bot 路由），Hive 不参与运行时推理。

## What Changes

1. **存储**（`server/db/migrations/0030_model_manager.sql`）：`model_profiles`
   （shared 账号共享 / device 设备私有副本，`config` jsonb + AES-256-GCM 加密的
   `secrets_sealed`）、`model_devices`（账号×设备绑定、设备凭据 `secret_hash`、
   当前档、`last_seen_at`）、`model_account_states`（账号 revision）。
2. **模型文档 schema**（`server/internal/modeldoc`）：Keel v2 模型文档的 Hive 归一
   版本——`schemaVersion=2`、`providers[]`（`access`、`wire`、capabilities）、
   `models[]`（`kind` 闭集九类 + 每 kind 能力校验）、`routes`（能力路由：
   text / vision / image / video / realtime / tts / asr / embedding / rerank /
   decision）。`credentials` 独立加密存储，配置里只保留 `secret:<NAME>` 引用。
3. **HTTP API slice**（`server/internal/httpapi/models.go`）：`/api/models/*`
   profiles CRUD/copy、devices register/list/select/heartbeat/offline、
   `GET /api/models/devices/{deviceId}/sync?revision=&wait=25` 长轮询、
   `GET /api/models/ws?deviceId=` WS revision 通知；新增 token scope
   `models:read` / `models:write`；设备凭据 `X-Model-Device-Secret`。
4. **Web 控制台** `/apps/models`：模型配置档（V1 快速表单：带视觉文本模型 +
   可选图片/视频/TTS/ASR 模型 + provider 端点与密钥）、能力路由、设备在线与选档、
   另存设备副本。
5. **CLI / OpenAPI**：新增 `hive models ...` 命令投影与契约再生成。
6. **文档**：Void 同步契约文档（`docs/models/hive-model-api.md`）。

## Non-goals

- 不替应用调用模型供应商；Hive 只存端点、凭据引用与模型组合并下发快照。
- 不做模型目录/价格/用量计费（价格永不入 schema）。
- 不引入 app 专属字段（`provider`/`decider`/`stt` 等仍属 Dive 自己的 profile）。

## Impact

- `server/db/migrations/0030_model_manager.sql`、`server/internal/modeldoc/*`、
  `server/internal/httpapi/models*.go`、`server/internal/httpapi/security.go`、
  `cli_operations.go`、`humanize.go`、`security_audit.go`、
  `server/api/openapi.json`、`cli/internal/cmd/*`、`apps/web/src/**`、`openspec/specs/model-manager/spec.md`。
