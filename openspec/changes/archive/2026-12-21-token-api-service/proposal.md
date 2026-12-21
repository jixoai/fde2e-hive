# Proposal: token-api-service

## Why

Owner 2026-12-21 要求：fde2e-hive 提供 "Token API" 应用服务——用授权码把 reply9842-rs
客户端的设备绑定到 Hive，按 WebSocket 在线状态提供配置与用量查询；授权码默认最多绑定
3 台设备（后台可改），支持生成/注销与批量应用配置模板；模板需要真正参数化（自动识别
参数字段，应用时必须填写，例如每个授权码背后不同的 Magpie APIKEY）；并由 Hive 对接
Magpie 用量查询接口，返回结构与 Magpie `/api/usage/requests` 一致。客户端应用
`jixoai/fde2e-token-api` 内置 reply9842-rs 内核、连接 Hive WebSocket，WebSocket 断开
即停止本地 kernel 服务。

## What Changes

1. **数据模型**（迁移 `0029_token_api.sql`）：
   - `token_api_templates`：账号级配置模板（JSON body + 自动识别的参数字段列表）；
   - `token_api_codes`：授权码（sha256 hash + AES-GCM sealed 明文、状态 active/revoked、
     `max_devices` 默认 3、模板绑定 + 非敏感 params + 加密 secret params）；
   - `token_api_devices`：授权码下的设备席位（deviceId、metadata、secret_hash、last_seen）。
2. **配置模板**：body 为 JSON 字符串，`{{param}}` 占位符自动识别为参数字段；保存时校验
   JSON 与字段元数据；应用时要求每个参数字段非空，替换后无残留占位符。模板更新递增
   version 并向在线设备推送新配置。
3. **授权码与批量应用**：生成（`TK-XXXX-XXXX-XXXX-XXXX`，明文仅创建/显式 reveal 出现）、
   注销/恢复、删除、修改席位上限、查看/解绑设备；`POST /api/token-api/templates/{id}/apply`
   支持一次为多个授权码分别填写参数并应用同一模板（all-or-nothing）。
4. **WebSocket 服务**（`GET /api/token-api/ws`，JSON 消息协议）：
   - 客户端首帧 `hello` 提交授权码 + 设备 id/secret + 设备信息；服务端校验/绑定设备席位
     （超限返回 `device_limit`），返回 `welcome`（设备、席位、已绑定其它设备、解析后的配置）；
   - 心跳、`seats` 广播、`config` 推送、`revoked`/`unbound` 强制断开；
   - `usage.query` / `usage.result` 在同一连接上查询 Magpie 用量。
5. **Magpie 用量对接**：服务端用 `MAGPIE_WEB_URL` + `MAGPIE_WEB_KEY` 登录 Magpie Web，
   按 API-KEY（掩码前缀/后缀匹配 `caller-keys`）解析 callerKeyId，代理
   `/api/usage/requests` 并保持返回 JSON 结构一致；`callerKeys`/`by.callerKey` 过滤为
   该 API-KEY 自身，避免泄露其它 key。
6. **REST API**（scope `tokenapi:read` / `tokenapi:write`；浏览器会话按账号；admin `all=1`
   可跨账号查看/管理）：templates CRUD、codes CRUD/revoke/restore/reveal/devices/unbind、
   batch apply、`POST /api/token-api/magpie/usage`（按 apiKey 查询用量）。
7. **Web 控制台**：`/apps/token-api` 页面——授权码列表/创建/席位/注销/设备详情、
   模板编辑（自动识别参数字段）、批量应用对话框（逐授权码填写参数）。
8. **CLI/契约**：OpenAPI 重新生成，全部新操作登记 `cli_operations.go` 并同步 CLI 生成表。

## Non-goals

- 不把 Magpie 的 APIKEY 暴露给客户端做直连查询；客户端只经 Hive WebSocket 查询用量。
- 不在 Hive 里存储 reply9842 隧道流量或转发代理流量；Hive 只做授权、配置与用量代理。
- 不实现客户端升级分发；客户端应用独立仓库交付。

## Impact

- `server/db/migrations/0029_token_api.sql`、`server/internal/magpie/**`、
  `server/internal/httpapi/tokenapi*.go`、`security.go`、`cli_operations.go`、
  `server/api/openapi.json`、`cli/internal/cmd/operations_generated.go`、
  `server/cmd/hive/main.go`、`server/internal/config/config.go`、`deploy/hive/env.example`、
  `apps/web/src/**`。
