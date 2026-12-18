## 1. 数据库迁移与服务端基础设施

- [x] 1.1 新增 PostgreSQL 迁移 `server/db/migrations/0034_service_callbacks_and_key_custody.sql`，为 `service_jobs` 添加回调配置/密文/状态列与索引，为 `service_signing_keys` 添加加密托管列与完整性约束（含完整 Down 迁移）。
- [x] 1.2 实现 `server/internal/httpapi/services_callbacks.go`：校验 `webhook`（公网 HTTPS + `netguard.DialControl` 防 SSRF + 禁重定向）与 `hive_tunnel`（仅接受账号归属、活跃且未过期的 tunnel 模式 HTTP/HTTPS endpoint）两类回调；实现 AES-256-GCM 绑定 AAD 加密存储 `callbackHeaders`/`callbackSecret`；实现 GitHub `repository_dispatch` 载荷封装与 `X-Hive-Signature-256` HMAC 签名；实现后台重试投递 worker 与审计记录。
- [x] 1.3 将回调入队接入所有任务终态路径（`report`、`failTransfer`、`remove`、`revoke`、`expireJobsBatch`）与 `runMaintenance`，并在 `POST /api/service-jobs` 幂等键指纹和 `GET /api/service-jobs/{id}` 脱敏响应中覆盖回调状态。
- [x] 1.4 实现服务端密钥加密托管能力（`server/internal/httpapi/service_keys.go`）：新增 `POST /api/service-keys/{id}/custody` 与 `GET /api/service-keys/{id}/custody` 端点、AES-256-GCM 绑定 AAD 加解密、512 KiB 大小限制、审计日志，并在密钥撤销与设备撤销事务中同步清除托管密文。

## 2. OpenAPI 契约与 CLI 实现

- [x] 2.1 在 `server/internal/httpapi/cli_operations.go` 注册托管端点映射，重新生成 `server/api/openapi.json`（`hive spec emit`）与 `cli/internal/cmd/operations_generated.go`（`hive gen`）。
- [x] 2.2 扩展 `cli/internal/cmd/private_services_runtime.go`：在 `hive service use` 支持 `--callback-url`、`--callback-tunnel`、`--callback-event-type`、`--callback-secret-file`、`--callback-header` 参数解析与帮助文档；在 `hive service status` 展示回调投递状态。
- [x] 2.3 扩展 `cli/internal/cmd/private_service_keys.go` 与 `cli/internal/cmd/private_service_signing.go`：Android `generate`/`import` 支持默认加密托管（`--local-only` 可关闭）；Apple `import` 支持 `--p12` + `--p12-password-file` 导入与加密托管（兼容原 `--identity`）；新增 `hive service key upload <key-id>` 与 `hive service key pull <key-id>` 子命令；更新 `list`/`inspect` 显示 `custodyMode`。
- [x] 2.4 更新 `cli/README.md` 与 `server/README.md` 说明回调与加密证书托管用法及安全边界。

## 3. 测试、验收与归档

- [x] 3.1 补充服务端单测与 PostgreSQL 集成测试：Webhook 回调 HMAC 验签与 GitHub `repository_dispatch` 投递、Hive Tunnel 回调校验与跨账号/跨模式拒绝、SSRF/私网地址拦截、失败重试退避、密钥托管上传/授权拉取/跨组拒绝/篡改 AAD 拒绝/跨提供端绑定/撤销清除密文。
- [x] 3.2 补充 CLI 回归测试：`service use` 回调参数解析与发送、`service status` 回调状态展示、Android/Apple 证书生成/导入并托管、跨设备/清本地后 `service key pull` 恢复并校验签名可用。
- [x] 3.3 执行 `gofmt`、`go vet`、`hive spec check`、`hive spec lint-cli`、`cli gen --check`、服务端 PostgreSQL `-race` 测试、CLI `-race` 测试、六平台交叉编译及 `openspec validate --strict`。服务端全仓测试另有已知无关的 `internal/contact/TestInboundForwardsExternalMail` 日期断言失败，`internal/db` 与 `internal/httpapi` 包测试通过。
