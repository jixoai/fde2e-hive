# 任务

> 目标：复核三项收口（按用户限流 / 跨源门 / 全响应 no-store）＋ 冻结向量；分支 `fix/webrtc-ice-hardening`。

## 1. 实现

- [x] 1.1 `apps/api/src/http/routes/webrtc.ts`：no-store 统一出口中间件（先于会话/守卫注册，
      错误路径全部继承，不散落手写）。
- [x] 1.2 同文件：`Sec-Fetch-Site: cross-site` → 403 `E_ORIGIN_FORBIDDEN`（大小写/空白归一；
      拦截位置在限流之前）。
- [x] 1.3 同文件：按会话用户限流桶（`webrtc:ice:user:<id>`，默认 20/min）→ 429 `E_RATE_LIMITED`
      + `Retry-After`；拒绝写 `webrtc.credential.rate_limited` 审计事实。
- [x] 1.4 `apps/api/src/config.ts`：`rateLimits.webrtcIcePerUser`（缺省 20 次/60s，注释记录
      change 出处与「未登录不占桶」语义）。
- [x] 1.5 `apps/api/src/domain/audit.ts`：登记 `webrtc.credential.rate_limited` 事件类型
      （口径对齐 `login.rate_limited`）。

## 2. 规格

- [x] 2.1 `openspec/specs/webrtc-turn-selfservice/spec.md` 经本 change 的 MODIFIED 增量更新：
      「登录用户自助领取 TURN 凭证」（跨源门 + 按用户限流 + 拒绝审计 + 未登录不占桶场景）、
      「响应契约」（全响应 no-store + 场景）。
- [x] 2.2 `openspec validate fix-webrtc-ice-hardening --strict` 通过；归档
      `openspec/changes/archive/2026-11-10-fix-webrtc-ice-hardening/`。

## 3. 测试（真 PG，隔离库 hive_test_wice）

- [x] 3.1 新增 `apps/api/test/webrtc-ice-hardening.test.ts`：跨源 403（含大小写变体、不签发、
      不占桶、桶满后仍 403 证明先于限流）。
- [x] 3.2 同文件：Sec-Fetch-Site 四态（缺失/same-origin/same-site/none）放行。
- [x] 3.3 同文件：默认 20/min/用户——前 20 次 200、第 21 次 429 + `Retry-After` + 审计事实；
      并行用户桶互不影响。
- [x] 3.4 同文件：未登录 401 不占桶（limit=1 下登录后首次仍可签发、第二次才 429）。
- [x] 3.5 同文件：no-store 全响应面（200/400/401/403/429/503 全覆盖断言）。
- [x] 3.6 `apps/api/test/webrtc-worker-client.test.ts`：冻结向量 1 例（复用 worker 测试 secret
      常量，钉 bodyHash + 签名 hex；shared 与 worker 双实现均等于绝对期望值）。
- [x] 3.7 `apps/api/test/username-config.test.ts`：钉 `webrtcIcePerUser` 默认档（20/60s）。
- [x] 3.8 全仓回归：api 套件全绿（28 文件 / 149 例）＋`pnpm lint` 0＋`pnpm -r typecheck`
      ＋web 测试与生产构建。

## 4. 收口

- [x] 4.1 报告更新：主仓 `.agents/reports/hive/turn-selfservice/steps.json` 陈旧数字修正
      （26 文件/124 例 → 复跑实况）＋截图矩阵补 403 封禁 / 网络错误两态＋统一生成器重生成
      report.html。
- [x] 4.2 提交推送 `fix/webrtc-ice-hardening`，ff 合入 main（线性历史，无 merge commit）。
- [x] 4.3 生产部署由主线程统一执行（本 change 不触碰生产）；待部署项：重建 api 镜像 →
      `up -d api` → 冒烟（第 21 次领取 429、跨源 `Sec-Fetch-Site: cross-site` 403、
      错误响应带 no-store）。
