# Proposal: dive-remote-config

## Why

FDE2E Dive（`jixoai/fde2e-dive`，基于 Freefall 二开的语音＋屏幕 Agent）需要商业账号与
远程配置能力（Owner 2026-12-17）：Hive 承载账号与远程连接，可查看设备在线状态并远程
修改其模型/模型服务配置；支持多设备共享配置档与设备私有副本；API key 由后台配置并加密。

## What Changes

1. **Dive 数据模型**（`0023_dive.sql` + 安全修复 `0024_dive_device_secret.sql`）：
   `dive_profiles`（shared / device 私有 + 加密 `secrets_sealed`）、`dive_devices`
   （账号×设备绑定、当前档、`last_seen_at`、设备凭据 `secret_hash`）、
   `dive_account_states`（账号 revision）。
2. **Dive API slice**（`server/internal/httpapi/dive.go`）：
   - 配置档：list/create/get/update/delete/copy（device 私有副本）；
   - 设备：register/list/select-profile/heartbeat/sync(long-poll)/save-profile/offline；
   - 同步：账号 revision + 进程内广播唤醒，长轮询最长 25s；activeProfile 明文下发，
     列表/详情掩码。
3. **权限与 scope**：token 白名单新增 `dive:read` / `dive:write`；浏览器会话直通；
   所有查询按 `account_id` 过滤。机器凭据额外绑定设备 secret（`X-Dive-Device-Secret` +
   `dive_devices.secret_hash`），device-scoped 请求不匹配统一 404；write-only 令牌的
   save-profile 响应掩码 activeProfile 密钥；浏览器属主可全览。
4. **密钥加密**：`endpointcrypto` 派生 AES-256-GCM key，AAD=`dive-profile/<id>`；
   审计只记录 profile/device 元数据。
5. **OpenAPI / CLI**：重生成 `server/api/openapi.json` 与 CLI 生成表；新增 `hive dive ...`
   命令投影；测试覆盖 auth/scope/生命周期/长轮询/跨账号隔离/DB 密文。
6. **Web 控制台**：`/apps/dive` 配置档与设备在线/选档/编辑页面。

## Non-goals

- 不替设备调用模型供应商；Hive 只存储/下发 URL 与 API key。
- 不实现 WebSocket/SSE 长连接（长轮询足够，穿透现有反代）。
- 不做跨账号共享配置档（配置档只属于单账号）。

## Impact

- `server/db/migrations/0023_dive.sql`、`server/db/migrations/0024_dive_device_secret.sql`、
  `server/internal/httpapi/dive*.go`、`security.go`、
  `cli_operations.go`、`humanize.go`、`server/api/openapi.json`、`cli/internal/cmd/operations_generated.go`、
  `apps/web/src/**`。
