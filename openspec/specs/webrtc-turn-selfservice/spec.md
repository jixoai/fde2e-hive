# webrtc-turn-selfservice Specification

## Purpose
把 webrtc-worker 的 TURN 凭证控制面开放给**登录用户自助领取**：Hive API 只把「已验证的
登录会话」转换为服务令牌调用（凭证仍由 webrtc-worker 单一签发点统一配额/封禁/审计），
网页端一键领取可粘贴的 `iceServers`（STUN + 短期 TURN username/credential）、可见 TTL
倒计时与今日配额；不下发任何长期密钥，不在审计/日志中留凭证明文。

## Requirements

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

### Requirement: 配额与封禁透传

Hive SHALL 原样透传 worker 的配额/封禁结果：并发或日额度耗尽 MUST 返回 429
（`E_TURN_CONCURRENT_QUOTA` / `E_TURN_DAILY_QUOTA`）并带 `Retry-After`；账号被封禁 MUST 返回
403 `E_TURN_BANNED`。Hive MUST NOT 自行放行、降级为无 TURN 的 STUN-only，或改写额度。

#### Scenario: 日额度耗尽

- **WHEN** 用户当日签发次数已达 worker 额度上限后再次领取
- **THEN** 返回 429 `E_TURN_DAILY_QUOTA` 且 `Retry-After` ≥ 1

#### Scenario: 封禁账号

- **WHEN** 被封禁的 Hive 账号请求领取
- **THEN** 返回 403 `E_TURN_BANNED`，不产生凭证

### Requirement: 依赖不可用与审计

worker 返回 5xx、网络超时、服务令牌失效，或未配置 `SERVICE_SECRET` 时，Hive MUST 返回
503 `E_UNAVAILABLE` 并带 `Retry-After`，MUST NOT 向浏览器透传 worker 的 401（避免误判登录失效）。
每次成功签发 SHALL 在 `auth_events` 写 `webrtc.credential.issue` 审计（含 sub/TTL/到期/配额），
审计 MUST NOT 含 credential、username、密码或签名；审计写入失败 MUST 使本次响应失败（fail-closed），
不得「已返回凭证但无审计」。

#### Scenario: worker 不可用

- **WHEN** webrtc-worker 返回 500 或连接失败
- **THEN** 返回 503 `E_UNAVAILABLE` 且 `Retry-After: 5`，响应体无凭证

#### Scenario: 审计无明文

- **WHEN** 一次领取成功并检查 `auth_events`
- **THEN** 存在 `webrtc.credential.issue` 行，且 `meta` 中不存在
  `credential`/`password`/`username` 字段

### Requirement: 「我的 WebRTC」页面

Web 控制台 SHALL 提供登录后可访问的 `/webrtc` 页面：一键「获取临时凭证」→ 展示可复制的
`iceServers` JSON、TTL 倒计时、今日配额（used/limit）；MUST 覆盖待领取（空）、加载、成功、
已过期与错误（429 配额、403 封禁、503 服务不可用、网络）状态；MUST 在 390/1280 宽度与亮暗
主题下可用。入口：hive 管理端「应用」组「WebRTC」条目（`webrtc:read`，admin 直通）与
accounts「我的应用」卡片（若可用）；accounts 用户端导航与顶栏账户菜单 MUST NOT 再有 WebRTC
入口。UI MUST 只组合 shadcn 官方底座件。

#### Scenario: 一键领取并复制

- **WHEN** 用户点击「获取临时凭证」
- **THEN** 页面展示 iceServers JSON、剩余有效时间与今日配额，复制按钮复制该 JSON

#### Scenario: 倒计时到期

- **WHEN** TTL 倒计时归零
- **THEN** 页面标记凭证已过期并提示重新获取，不继续展示为可用凭证

#### Scenario: 配额错误

- **WHEN** 领取返回 429
- **THEN** 页面显示配额耗尽说明与建议等待时间，提供重试入口

### Requirement: 部署接线

api 容器 SHALL 通过 `WEBRTC_WORKER_BASE_URL` 指向 `webrtc-worker:8806`（compose 网络）并复用
既有 `SERVICE_SECRET`（与 webrtc-worker 同值）；缺失 `SERVICE_SECRET` 时启动告警且接口返回
503。生产环境变更（重建 api 镜像/重启容器/env 注入）SHALL 由部署线执行并在 change 中留待办，
MUST NOT 由本 change 直接修改生产。

#### Scenario: 容器网络调用

- **WHEN** 生产 api 容器请求 `GET /api/webrtc/ice`
- **THEN** 经 `http://webrtc-worker:8806` 完成签名调用，不经过公网

#### Scenario: 缺配置明确失败

- **WHEN** `SERVICE_SECRET` 未注入
- **THEN** 接口返回 503 `E_UNAVAILABLE` 并在启动日志给出配置告警，绝不静默降级
