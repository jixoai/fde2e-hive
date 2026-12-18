# 设计：异步任务回调与证书加密托管

## 1. 异步任务回调（`--callback-url` / `--callback-tunnel`）

### 1.1 目标形态（对齐 Issue #11 §3）

调用方在发起长耗时任务（如 Apple 公证、APK 签名）时，可在 `POST /api/service-jobs` 指定回调配置：
- `callbackUrl`：公网 `https://` URL（允许本地测试模式注入自定义 HTTP client），禁止内嵌 userinfo，长度 ≤ 2048，校验不允许明显内网字面量；出站拨号统一挂接 `netguard.DialControl` 防止 DNS rebinding / SSRF，并禁用自动跟随重定向（`http.ErrUseLastResponse`）。
- `callbackTunnelId`（可选）：调用方显式指定本账号名下一条处于 `active` 且未过期的 `mode='tunnel'` HTTP/HTTPS `tunnel_endpoints`（`protocol <> 'tcp'`）。若调用方只传了 `callbackUrl` 且其 host 匹配本账号名下某条活跃 HTTP/HTTPS tunnel 的 `fqdn`，服务端也会自动识别为 `callbackKind = "hive_tunnel"` 并记录 `callback_tunnel_id`；若显式传了 `callbackTunnelId`，服务端校验其归属当前账号且状态有效，自动拼接 `https://<fqdn>/hive-callback`（或使用调用方传入的同 host `callbackUrl`）。投递前会再次确认该 endpoint 仍为活跃 tunnel 且 FQDN 未改变。
- `callbackHeaders`（可选，最多 8 个头，单个值 ≤ 1024 字节，过滤 `Host`/`Content-Length`/`X-Hive-*` 保留头）：用于 GitHub API Webhook/Dispatch 所需的 `Authorization: Bearer ...`、`Accept: application/vnd.github+json`、`X-GitHub-Api-Version` 等认证头；在数据库中以 AES-256-GCM（AAD 绑定 `service-job-callback-headers\x00<jobID>\x00<accountID>`）加密存储在 `callback_headers_enc`。
- `callbackSecret`（可选，16–256 字节）：用于对回调体做 HMAC-SHA256 签名并附在 `X-Hive-Signature-256: sha256=<hex>`（兼容 GitHub Webhook 验签风格）；同样用 AES-256-GCM 绑定 job/account AAD 存储在 `callback_secret_enc`。
- 载荷结构：默认发送标准 JSON 事件（`event`、`deliveryId`、`job`）；当目标为 GitHub `https://api.github.com/repos/<owner>/<repo>/dispatches` 或调用方显式指定 `callbackEventType` 时，封装 GitHub `repository_dispatch` 兼容载荷 `{"event_type":"...","client_payload":{...}}`，可直接触发 GitHub Actions。

### 1.2 持久化状态机与可靠投递

- `service_jobs` 新增列：`callback_url`、`callback_kind`、`callback_tunnel_id`、`callback_event_type`、`callback_headers_enc`、`callback_secret_enc`、`callback_status`、`callback_attempts`、`callback_last_status`、`callback_last_error`、`callback_next_attempt_at`、`callback_delivered_at`。
- 创建任务含回调配置时 `callback_status = 'armed'`，幂等键指纹覆盖回调配置。
- 任意终态流转路径（`report`、`failTransfer`、`remove`、`revoke`、`expireJobsBatch`）在同一 SQL `UPDATE` 中把 `armed` 转为 `pending` 并设置 `callback_next_attempt_at=now()`，触发非阻塞内存通道唤醒投递协程。
- 后台 worker 扫描 `callback_status='pending' AND callback_next_attempt_at<=now()`（`FOR UPDATE SKIP LOCKED`），按指数退避（最多 5 次）执行出站 HTTP POST，记录脱敏审计事件（`service.job.callback`），并在 `GET /api/service-jobs/{id}` 返回脱敏后的 `callback` 对象。

## 2. Apple 与 Android 证书加密托管（Encrypted Key Custody）

### 2.1 存储与加密边界

- 在 `service_signing_keys` 增加托管字段：`custody_mode`（`local_only` / `hive_encrypted`）、`custody_blob_enc`、`custody_meta_enc`、`custody_sha256`、`custody_updated_at`。
- 加密密钥派生优先专用环境变量 `HIVE_SIGNING_CUSTODY_KEY`，未显式配置时回退 `s.cfg.AuthSecret`（通过 `endpointcrypto.DeriveKey`）；AAD 严格绑定 `service-signing-custody\x00<accountID>\x00<groupName>\x00<keyID>\x00<kind>\x00<fingerprint>`。
- PKCS#12 托管载荷上限 512 KiB，解锁口令上限 4 KiB（路由 `MaxBodyBytes` 设为 1 MiB）。CLI 在登记密钥前检查文件大小、权限与口令格式。
- 上传托管（`POST /api/service-keys/{id}/custody`）要求 `services:manage` + 密钥所属 `provider_id` 设备凭据 + 密钥未撤销且未过期；拉取托管（`GET /api/service-keys/{id}/custody`）要求 `services:manage` + 同账号同组有效设备凭据 + 密钥未撤销；两次操作均写脱敏审计事件。
- 密钥撤销与设备撤销在同一事务中清除托管密文并将 `custody_mode` 重置为 `local_only`。
- 签名服务引用跨提供端密钥时，数据库仍强制账号与分组匹配，并在触发器内要求密钥有效且处于 `hive_encrypted`；服务注册、任务创建、拉取与密钥撤销按稳定顺序锁定密钥登记设备，避免撤销和跨提供端绑定竞态。设备撤销会一并停用引用该设备托管密钥的服务。

### 2.2 CLI 工作流与兼容策略

- Android `generate`/`import` 默认上传加密托管至 Hive（传 `--local-only` 可仅留本地）。
- Apple `import` 支持 `--p12` + `--p12-password-file` 导入并默认加密托管，同时兼容原 `--identity` 本地钥匙串模式。
- 新增 `hive service key upload <key-id>` 与 `hive service key pull <key-id>` 子命令；拉取前严格校验 PKCS#12 证书 SHA-256 指纹与有效期匹配 Hive 清单，并落盘受限权限目录（`0700`/`0600`）。

## 3. OpenAPI 与 CLI Parity

- `POST /api/service-keys/{id}/custody` → `service-keys-custody-upload` → `hive service key upload|hive service key generate|hive service key import`
- `GET /api/service-keys/{id}/custody` → `service-keys-custody-pull` → `hive service key pull`
