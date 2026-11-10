# Tasks: feat-hive-turn-selfservice

> 工作流：COMPACT-WORKFLOW + RemixCode（本项目禁用 Codex；子代理交叉复核）。
> 规格单源＝本 change specs；凭证只由 webrtc-worker 签发；价格永不入 schema。

## T1 · 共享签名与 API 客户端

- [x] **T1.1 `packages/shared/src/webrtc-service-auth.ts`**：固化 webrtc-worker
  `X-FDE2E-Service/Timestamp/Nonce/Signature` 的 canonical string、body sha256、HMAC 签名与
  nonce 生成（客户端侧唯一实现）。
  - 验收：与 `apps/webrtc-worker/src/auth/serviceToken.ts` 对同一 (method/path/ts/nonce/body/service)
    产出逐字一致（漂移锁用例）。
- [x] **T1.2 `apps/api/src/domain/webrtcWorker.ts`**：服务客户端（签名调用
  `POST /v1/turn-credentials`、超时、错误码/`Retry-After` 透传、未配置 → 专用错误）。
  - 验收：fake fetch 断言请求头/body；429 携带 retryAfterSec；401/5xx 归一为不可用。

## T2 · Hive API

- [x] **T2.1 配置**：`WEBRTC_WORKER_BASE_URL`（默认 `http://127.0.0.1:15450`）与
  `WEBRTC_WORKER_TIMEOUT_MS`；`SERVICE_SECRET` 复用（缺失时 503 并告警）。
- [x] **T2.2 路由 `GET /api/webrtc/ice`**：会话 + 强改密门；以当前用户 username 为 account、
  `hive-<username>` 为 sub、`via=hive`；返回 iceServers/ttl/expiresAt/quota，`no-store`。
- [x] **T2.3 错误映射**：429 两码 + `Retry-After`；403 `E_TURN_BANNED`；worker 5xx/网络/
  `E_SERVICE_UNAUTHENTICATED` → 503 `E_UNAVAILABLE` + `Retry-After`；不向浏览器透传 401。
- [x] **T2.4 审计**：成功签发写 `webrtc.credential.issue`（sub/TTL/expiresAt/配额；无
  credential/username/密码）；审计失败 fail-closed（500，不回凭证）。
- [x] **T2.5 装配**：`app.ts` 挂载 `/api/webrtc`；`deps`/`createDeps` 注入客户端（测试可替换）。

## T3 · Hive Web

- [x] **T3.1 数据层**：`api.webrtcIce()` + 类型；`useWebrtcIce()` mutation。
- [x] **T3.2 「我的 WebRTC」页 `/webrtc`**：一键获取；iceServers JSON（可复制）；TTL 倒计时
  （到期自动标记）；今日配额进度；待领取/加载/成功/过期/错误（429/403/503/网络）状态。
- [x] **T3.3 入口与路由**：账户中心按钮 + 顶栏用户菜单项 + 懒加载路由；390/1280 可用。
  - 验收：视觉只用 shadcn 官方底座件；亮暗主题与窄屏无溢出。

## T4 · 验证与交付

- [x] **T4.1 API 测试**：未登录 401、成功契约、配额 429+Retry-After、封禁 403、worker 5xx→503、
  审计无明文、客户端传 account 被忽略（只签自己）。
- [x] **T4.2 Web 测试**：请求 URL/方法；成功渲染 JSON/TTL/配额；429 与服务错误文案。
- [x] **T4.3 绿门**：`pnpm lint`、`pnpm -r typecheck`、`pnpm test`、`pnpm --filter @fde2e-hive/web build`。
- [x] **T4.4 截图审计**：390/1280 × 亮暗 × {待领取/成功/过期/配额错误/服务错误} 矩阵，
  manifest + 报告落主仓 `.agents/reports/hive/turn-selfservice/`。
- [x] **T4.5 部署待办**：compose api env 补 `WEBRTC_WORKER_BASE_URL`；核对生产 env 已有
  `SERVICE_SECRET`；生产重部署（镜像 tag + 重启 api）写 S6c 待办，不擅自改生产。
- [x] **T4.6 归档**：`openspec/changes/archive/` 归档、提交推送、合回 main（rebase 后 ff）。
