# Proposal: feat-hive-turn-selfservice

## Why

S4 `webrtc-worker-service` 已把公共 TURN 数据面与凭证控制面做好，但凭证只能由**服务令牌**
（`SERVICE_SECRET` + HMAC 签名）向 `webrtc-worker` 领取。真实用户手里没有服务令牌：
omni 等服务端可以代取，登录网页的普通用户却没有一条「我自己拿一张临时 TURN 凭证」的
官方入口。结果是 WebRTC 官方 TURN 对「人」不可用——只能等我方后端代签，或让用户自建 TURN。

本 change 补齐用户侧最后一公里：Hive 登录用户（含子账号）在网页上**一键自助领取**短期
TURN 凭证与可直接粘贴的 `iceServers` JSON，供本机 omni 等客户端使用。凭证仍由 webrtc-worker
统一签发（配额、封禁、审计、TTL 数学不变），Hive API 只做**登录态 → 服务令牌**的可信转换，
绝不下发 `SERVICE_SECRET` 或长期密钥。

硬约束：价格永不入 schema；审计与响应无密码/密钥明文；Hive 不自行铸造凭证（单一签发点）；
生产 env 只核对、不擅自改动（缺项写待办给主线程）。

## What Changes

- **Hive API `GET /api/webrtc/ice`**（登录会话 + 强改密门）
  - 以 `SERVICE_SECRET` 服务令牌调用 webrtc-worker `POST /v1/turn-credentials`，
    `account` = 当前登录账号用户名，`sub` = `hive-<username>`，`via = "hive"`；
  - 返回 `{ iceServers, ttl, expiresAt, quota: { used, limit, concurrentUsed, concurrentLimit } }`，
    `Cache-Control: no-store`；
  - 配额/封禁透传：429（`E_TURN_CONCURRENT_QUOTA` / `E_TURN_DAILY_QUOTA` + `Retry-After`）、
    403 `E_TURN_BANNED`；worker 5xx/网络/签名失效 → 503 `E_UNAVAILABLE` + `Retry-After`；
  - 审计 `webrtc.credential.issue`（auth_events；只记 sub/TTL/到期/配额，无 credential/username）；
  - 不接受客户端传入 account/sub（防越权代签），TTL 固定走 worker 默认。
- **共享签名工具** `packages/shared/src/webrtc-service-auth.ts`：把 webrtc-worker 的
  `X-FDE2E-*` canonical string / HMAC / nonce 生成固化为唯一客户端签名实现，供 Hive API 调用。
- **Hive Web「我的 WebRTC」页 `/webrtc`**
  - 一键「获取临时凭证」→ 展示 `iceServers` JSON（可复制）、TTL 倒计时、今日配额进度；
  - 覆盖待领取（空）、加载、成功、过期、错误（含配额 429/封禁 403/服务 503）状态；
  - 账户中心与顶栏菜单入口；390/1280 × 亮暗截图矩阵。
- **部署接线（仓库资产，不动生产）**：`deploy/hive/docker-compose.yml` 的 api 容器补
  `WEBRTC_WORKER_BASE_URL=http://webrtc-worker:8806`、`WEBRTC_WORKER_TIMEOUT_MS=5000`；
  `SERVICE_SECRET` 已由既有 env 注入（与 webrtc-worker 同值）。生产需重新部署 api 镜像并
  重启容器（S6c 待办）。
- **测试**：API 覆盖未登录 401 / 成功 / 配额耗尽 429+Retry-After / 封禁 403 / worker 5xx→503 /
  审计无明文 / 不接收 account 参数；web 单测覆盖请求、渲染、错误与配额文案；typecheck/lint/build。

## Impact

- 受影响代码：`apps/api`（config/deps/app/routes/domain/audit）、`apps/web`（api/hooks/router/
  account-page/authed-shell/新页）、`packages/shared`（新增签名模块）、`deploy/hive`（compose/env 文档）。
- 数据：无 schema 变更（auth_events 已有 append-only 表，仅新增事件类型）。
- 契约：新增 `GET /api/webrtc/ice`；不改动 `webrtc-worker` 既有 `/v1/*` 契约。
- 风险：凭证签发额度由 worker 权威控制；Hive 侧仅转发与审计，不缓存凭证、不落库明文。
