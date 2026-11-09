# Change: webrtc-worker-service

## Why

一期（`feat-webrtc-public-stun`）只交付**公共 STUN-only**（`webrtc.fde2e.com:3478`）：
无 TURN relay、无凭证、无配额、无观测。对称 NAT / 严格企业网络下 P2P 直连失败时，
客户端仍只能依赖各自自建 coturn（`TURN_SECRET` 本地下发）——凭证面分散、无法按
账号/子账号统一签发与计量，也无法在滥用时快速封禁。

WebRTC 二期（S4）需要一条**公共 TURN 数据面**（独立 coturn 栈）与一个**统一凭证控制面**
（`webrtc.worker`）：按账号签发短时 TURN 凭证、执行并发/日额度、落审计与用量观测，
并让 omni / hive 以服务令牌调用。Owner 2026-11-09 指令：一次做到底。

## What Changes

- **新增 `apps/webrtc-worker`**（Node 24 + TS + Hono，同 pnpm workspace，独立进程）：
  - `POST /v1/turn-credentials`：HMAC 服务令牌鉴权（`SERVICE_SECRET` 签名规范，见 design §2）；
    按 `account` / `sub` 签发 coturn REST 临时凭证（`username=<expiry>:<sub>`，
    `password=base64(HMAC-SHA1(TURN_SECRET, username))`）；TTL 默认 3600s 可配。
  - 配额：并发有效凭证数 + 24h 滚动日额度（`usage_quotas` / `turn_credentials`，
    迁移 `0003`）；封禁账号拒绝签发（403）；超额 429 + `Retry-After`。
  - 审计 `turn.credential.issue` / `turn.credential.denied` / 配额与封禁管理动作
    （`webrtc_events`，**不含密码/凭证明文**）。
  - `GET /v1/ice`：无鉴权仅返回公共 STUN（保持一期响应形态与缓存语义）；携服务令牌 +
    `account` 时返回 STUN + 带临时凭证的 TURN。
  - `GET /healthz`：DB 存活 + coturn 可达探针（STUN Binding，UDP）。
  - 管理 API（服务令牌）：配额读写、封禁/解封、用量统计、活跃凭证查询。
- **新增迁移 `db/migrations/0003_webrtc_worker.sql`**：`turn_credentials` /
  `usage_quotas` / `webrtc_events`（无价格字段；时间一律 timestamptz）。
- **新增 `deploy/webrtc-worker/`**：公共 TURN 独立栈（coturn `--use-auth-secret`、
  监听 `3479/udp+tcp`、relay `49310-49350/udp`，与一期 STUN 3478、omni 内部 TURN
  3480/49210-49250 完全隔离）；复用 `fde2e/omni-coturn` 镜像与 `turn-healthcheck`
  的 TURN / STUN_ONLY 探针；compose、env 模板、README（上线/防火墙/回滚）。
- **新增 OpenResty vhost**：`webrtc.worker.fde2e.com`（凭证/管理 API）＋
  `webrtc.fde2e.com/v1/ice` 由静态 JSON 升级为反代 worker（保留
  `stun:webrtc.fde2e.com:3478` 形态、worker 不可用时回退静态 STUN，客户端零变更）。
- **omni 集成契约**（只读参考，不改 omni 仓）：向导 WebRTC 段新增
  「FDE2E 官方 TURN（自动凭证）」选项与新装默认值，给出精确 diff 建议；
  实现由 omni 后续 change 合并。

## Impact

- 仅 `fde2e-hive-v0` 本仓（新增 app / 迁移 / 部署资产 / openspec）。**不改** omni 仓、
  不改其他工作树、不改 `openspec/changes/accounts-registration/`。
- 新增对外媒体端口（**待 PORT.md 登记**）：`3479/TCP+UDP`（公共 TURN 监听）、
  `49310-49350/UDP`（公共 TURN relay 段）。HTTP 服务域名免登记。
- 运行期新增秘密：`SERVICE_SECRET`（服务间 HMAC 密钥）、`TURN_SECRET`（coturn
  static-auth-secret）——只经环境注入，禁入仓库/日志/文档明文。
- 依赖：不新增第三方包（复用 hive 已锁的 hono / zod / pg / vitest 版本）。

## Non-Goals

- 多地域 / 多节点 / IPv6 / 带宽计费（本期只做凭证、配额计数与审计观测）。
- Prometheus / 告警后端接入（本期管理 API 提供 JSON 用量统计；指标导出另立）。
- `admin-webrtc.fde2e.com` 独立管理前端（管理 API 已可用；UI 若做另立 change）。
- omni 代码实际合入（本 change 只给契约与精确 diff 建议）。
- hive 登录用户自助申请 TURN 的前端页面（worker 只做服务间 API；hive 侧调用路由另立）。
- 已签发凭证的提前吊销（coturn REST 凭证天然在 TTL 内有效；封禁只阻断新签发，
  文档明确此边界）。
