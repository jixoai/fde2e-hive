# webrtc-turn-selfservice Specification

## MODIFIED Requirements

### Requirement: 登录用户自助领取 TURN 凭证

Hive SHALL 提供登录会话可访问的 `GET /api/webrtc/ice`（强改密门同样生效），由服务端以
`SERVICE_SECRET` 服务令牌向 webrtc-worker `POST /v1/turn-credentials` 领取该登录账号的临时
TURN 凭证。请求 MUST NOT 接受客户端指定 `account`/`sub`/`ttlSeconds`：`account` MUST 取当前
会话用户 username、`sub` MUST 为 `hive-<username>`、`via` MUST 为 `hive`。未登录 MUST 返回
401 `E_UNAUTHENTICATED`；初始密码未改 MUST 返回 403 `E_PASSWORD_CHANGE_REQUIRED`。

本路由防护（跨源门与按用户限流）见「跨源防护」与「按用户限流与拒绝审计」两条要求。

#### Scenario: 登录用户领取成功

- **WHEN** 已登录用户在浏览器请求 `GET /api/webrtc/ice`
- **THEN** 返回 200，凭证的 `username` 前缀为到期时间、`sub` 段为 `hive-<username>`，
  且 worker 侧完成一次凭证签发与配额记账

#### Scenario: 未登录拒绝

- **WHEN** 无会话 cookie 请求 `GET /api/webrtc/ice`
- **THEN** 返回 401，不签发凭证、不写签发审计

#### Scenario: 不接受代签参数

- **WHEN** 登录用户请求 `GET /api/webrtc/ice?account=other&sub=other&ttlSeconds=86400`
- **THEN** 实际签发的仍是当前用户的 `account`/`sub`，客户端参数被忽略

### Requirement: 响应契约

成功响应 SHALL 为
`{iceServers:[{urls:[stun]},{urls:[turn-udp,turn-tcp],username,credential}],ttl,expiresAt,quota}`，
其中 `ttl` 为凭证剩余有效秒数、`expiresAt` 为绝对到期时间；`quota` SHALL 含 24h 日额度
`used`/`limit` 与并发额度 `concurrentUsed`/`concurrentLimit`。本路由**全部响应**（含成功与
401/403/429/503 等错误路径）MUST 带 `Cache-Control: no-store`（由路由级统一出口实现，MUST NOT
只在成功路径手写；change fix-webrtc-ice-hardening 收紧），MUST NOT 含 `TURN_SECRET`、
`SERVICE_SECRET` 或签名原文。

#### Scenario: 可粘贴的 ICE 配置

- **WHEN** 领取成功
- **THEN** `iceServers` 可直接作为浏览器 `RTCPeerConnection` 配置使用，
  含 STUN 与带临时 username/credential 的 TURN UDP/TCP 条目

#### Scenario: 不缓存

- **WHEN** 检查成功响应头
- **THEN** `Cache-Control` 为 `no-store`，凭证不进入任何共享缓存

#### Scenario: 错误响应同样不缓存

- **WHEN** 任一错误路径返回（401/403/429/503）
- **THEN** 响应同样带 `Cache-Control: no-store`（拒绝语义与退避信息不进任何缓存）

## ADDED Requirements

### Requirement: 跨源防护（Sec-Fetch-Site 门）

本路由是有副作用的 GET，全局 Origin 门只校验非 GET、盖不住跨源顶层导航——请求带浏览器发出的
`Sec-Fetch-Site: cross-site` MUST 403 `E_ORIGIN_FORBIDDEN`（大小写/空白归一）且 MUST NOT
触发签发；头缺失、`same-origin`、`same-site`、`none` MUST 放行（curl/omni/桌面端等非浏览器
客户端零影响）。跨源拒绝 MUST 先于限流判定（不消费限流桶）。

#### Scenario: 跨源请求拒绝

- **WHEN** 已登录用户（浏览器）带 `Sec-Fetch-Site: cross-site` 请求 `GET /api/webrtc/ice`
- **THEN** 返回 403 `E_ORIGIN_FORBIDDEN`，不签发凭证，且不消费该用户限流桶

### Requirement: 按用户限流与拒绝审计

本路由 SHALL 有按**会话用户**的独立限流桶（键 `webrtc:ice:user:<id>`，默认 20 次/分钟/用户，
随 `rateLimits` 配置可覆写）；超限 MUST 返回 429 `E_RATE_LIMITED` 且带 `Retry-After`（≥1 秒），
MUST NOT 触发签发。未登录（401）MUST NOT 占用限流桶（会话先解析）。限流拒绝 SHALL 在
`auth_events` 记事实行 `webrtc.credential.rate_limited`（meta 只含 `scope`/`limit`/`windowMs`，
无明文；口径对齐既有 login 限流 gate）。

#### Scenario: 超限限流

- **WHEN** 窗口内该用户领取次数已达上限（默认 20 次/分钟）后再次请求
- **THEN** 返回 429 `E_RATE_LIMITED` 且 `Retry-After` ≥ 1，不触发签发，并留
  `webrtc.credential.rate_limited` 审计事实（仅 scope/limit/windowMs）

#### Scenario: 未登录不占桶

- **WHEN** 无会话 cookie 请求被 401 拒绝后，同一浏览器登录再领取
- **THEN** 401 未占用限流桶，登录后首次领取正常签发
