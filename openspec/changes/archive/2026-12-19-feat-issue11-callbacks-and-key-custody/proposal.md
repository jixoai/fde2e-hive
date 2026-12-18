## Why

Issue #11 明确提出了两项当前 PR #12 尚未覆盖的核心交付要求：

1. **异步任务回调（`--callback-url`）**：调用方通过 `hive service use` 提交长耗时任务（例如 30 分钟以上的 Apple 公证或远程 APK 签名）时，需要注册 `callback-url`（支持公网 HTTPS GitHub Webhook / Dispatch 端点或用户通过 Hive Tunnel 暴露的本地公网回调端点），让 CI/CD 或本地工作流无需原地阻塞等待，任务终态时由 Hive 主动投递可验签的回调通知。
2. **Apple 与 Android 证书统一托管（Encrypted Key Custody）**：Issue #11 第 2 点要求 Hive 在服务注册之上提供“Apple 证书托管、Android 证书生成和托管、签名服务”一条龙能力，解决多设备/团队密钥分散混乱与换机恢复问题。当前 PR #12 仅在 Hive 保存了公开元数据，私钥材料只停留在单台提供端，导致换机或新提供端接入无法拉取托管材料。

## What Changes

- **任务回调登记与投递**：
  - 在 `service_jobs` 增加加密持久化回调配置与投递状态字段（`callback_url`、`callback_kind`、`callback_tunnel_id`、`callback_event_type`、`callback_headers_enc`、`callback_secret_enc`、`callback_status`、`callback_attempts`、`callback_last_status`、`callback_last_error`、`callback_delivered_at`、`callback_next_attempt_at`）。
  - `POST /api/service-jobs` 支持提交 `callbackUrl`（及可选 `callbackTunnelId`、`callbackEventType`、`callbackHeaders`、`callbackSecret`），支持两种模式：
    - `webhook`：任意公网 `https://` 回调地址（如 GitHub `repository_dispatch` / `workflow_dispatch` / Webhook URL），由 `netguard.DialControl` 强防 SSRF，禁用重定向。
    - `hive_tunnel`：指向本账号名下有效 HTTP/HTTPS Hive Tunnel 的公网地址，由 Hive 校验隧道归属与活跃状态后登记并绑定 `callback_tunnel_id`。
  - 任务进入终态（`succeeded` / `failed`，含提供端 report、上传失败、服务移除、设备撤销、任务超时过期）时，服务端在事务内将待投递回调置为 `pending`，由后台 worker 按指数退避（最多 5 次）投递签名 JSON 载荷（`X-Hive-Signature-256`、`X-Hive-Delivery`、`X-Hive-Event: service.job.completed`），同时记录审计事件并在 `GET /api/service-jobs/{id}` 返回脱敏后的回调状态摘要（不回传密钥与自定义头明文）。
  - CLI `hive service use` 新增 `--callback-url`、`--callback-tunnel`、`--callback-event-type`、`--callback-secret-file`、`--callback-header`（可重复），并在 `hive service status` 展示回调状态。
- **Android / Apple 证书加密托管与拉取**：
  - 在 `service_signing_keys` 增加加密托管列（`custody_mode`、`custody_blob_enc`、`custody_meta_enc`、`custody_sha256`、`custody_updated_at`），采用 AES-256-GCM 密文落盘并以 `(account_id, group_name, key_id, kind, fingerprint)` 绑定 AAD；服务端校验上传大小上限与权限。
  - 新增 `POST /api/service-keys/{id}/custody`（上传/更新加密托管材料）与 `GET /api/service-keys/{id}/custody`（同账号同组授权提供端受审计拉取解密材料），在密钥撤销后立即拒绝拉取并清除托管密文，在提供端撤销时同步清理该设备密钥的托管密文。
  - CLI 扩展：
    - `hive service key generate android` 与 `hive service key import android` 默认将本地生成/导入的 PKCS#12 与解锁口令加密上传托管至 Hive，同时保留 `--local-only` 供零托管策略使用。
    - `hive service key import apple` 支持传入 `--p12` + `--p12-password-file`（及可选 `--notary-profile`）将 Apple 签名证书 PKCS#12 加密托管到 Hive，同时兼容原有 `--identity` 本地钥匙串模式。
    - 新增 `hive service key pull <key-id>` 与 `hive service key upload <key-id>` 命令，允许同组授权提供端将 Hive 托管的 Android/Apple 证书安全拉取回本地受限目录并校验 SHA-256 指纹与有效期一致。
- **契约、文档与验收**：
  - 同步更新 PostgreSQL 迁移 `0034_service_callbacks_and_key_custody.sql`、`server/api/openapi.json`、`cli/internal/cmd/operations_generated.go`、`cli/README.md`、`server/README.md` 与 `openspec/specs/private-device-services/spec.md`。

## Capabilities

### Modified Capabilities

- `private-device-services`：新增异步任务回调（GitHub Webhook 与 Hive Tunnel 两种形态）以及 Android/Apple 签名证书的 Hive 加密托管、授权拉取与撤销清理规范。

## Impact

- 服务端：新增迁移 `0034_service_callbacks_and_key_custody.sql`，新增回调投递与托管 API，扩展维护任务与审计事件。
- CLI：扩展 `hive service use`、`hive service status`、`hive service key generate|import|list|inspect` 并新增 `hive service key pull|upload`；保持现有零托管命令向后兼容。
- 安全边界：回调出站强防 SSRF 与禁用重定向，自定义回调头/密钥与托管私钥材料在 DB 中全部 AES-256-GCM 绑定 AAD 加密落盘，审计与日志严禁泄露明文。
