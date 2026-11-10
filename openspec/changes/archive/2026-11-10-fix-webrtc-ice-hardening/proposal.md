# fix-webrtc-ice-hardening — 提案

## 背景

「我的 WebRTC」（change `feat-hive-turn-selfservice`，已交付）经对抗复核（SHIP 8.5/10，无阻塞）
指出三项应在生产上线前收口的加固项与一项测试口径问题：

- **N1 限流缺失**：`GET /api/webrtc/ice` 是有副作用的 GET（触发 TURN 凭证签发、消耗 worker 侧
  日/并发配额），但路由自身未挂任何限流——登录用户脚本连点即可把当日额度烧尽
  （对照既有 `tunnels.ts` 的 `tunnelApplyPerIp` 模式，本路由此前连一个桶都没有）。
- **N2 有副作用 GET 免 Origin 门**：全局 `originCheck` 只校验非 GET/HEAD/OPTIONS
  （`apps/api/src/http/middleware.ts`），而 SameSite=Lax 的会话 cookie 会随**跨源顶层导航**发出
  → 任意站点可诱使已登录用户触发签发并烧配额（CSRF 语义）。
- **N3 错误路径无 no-store**：`Cache-Control: no-store` 此前只在成功路径手写
  （`webrtc.ts` 成功分支），401/403/429/503 等错误响应未带——拒绝语义与退避信息可能被缓存。
- **N4 签名断言仅镜像等价**：hive 侧此前只断言「shared 客户端签名实现 == worker 验签实现」
  输出相等（镜像断言），未钉固定向量——两侧同时漂移（如 canonical 串改动）仍然会绿。

## 变更内容

1. **按会话用户独立限流**（默认 20 次/分钟/用户，键 `webrtc:ice:user:<id>`）：配置走既有
   `rateLimits` 结构（新增 `webrtcIcePerUser`，有缺省、测试可覆写）；超限 429 `E_RATE_LIMITED`
   + `Retry-After`（≥1），不触发签发；拒绝写审计事实 `webrtc.credential.rate_limited`
   （meta 只含 scope/limit/windowMs，无明文——口径对齐既有 login 限流 gate 的
   `login.rate_limited`）。未登录 401 不占桶（会话先解析）。
2. **跨源门（Sec-Fetch-Site）**：本路由收到浏览器发出的 `Sec-Fetch-Site: cross-site`
   MUST 403 `E_ORIGIN_FORBIDDEN`；头缺失/`same-origin`/`same-site`/`none` 一律放行
   （curl/omni/桌面端零影响）。跨源门**先于限流**：跨源请求不消费会话用户桶（否则又添一条
   烧配额路径）。
3. **no-store 统一出口**：路由级中间件对本路由**全部响应**（含 401/403/429/503）加
   `Cache-Control: no-store`，不再散落手写。
4. **冻结向量**：api 测试复用 worker 侧 VECTOR（同 secret 常量 + 同 method/path/ts/nonce/body
   → 期望 bodyHash/签名 hex 逐字一致），钉住绝对期望值，任一侧实现漂移即红。
5. **测试与报告**：新增 `apps/api/test/webrtc-ice-hardening.test.ts`（5 例）；`webrtc-worker-client.test.ts`
   增冻结向量 1 例；config 测试钉默认限流档；交付报告数字修正并补 403/503 相关截图状态。

## 非目标

- 不改 worker 侧配额/封禁权威语义；不改全局 `originCheck`（其余路由非 GET 语义不动）；
- 不引入分布式限流（单实例内存滑动窗口与既有 gate 同构；多实例化时随既有方案统一替换共享存储）；
- 不加 IP 桶（本路由按会话用户分桶；未登录请求在会话层即 401，无 IP 面可烧）。

## 影响

- 兼容性：全部为**收紧**（此前无门/无桶/错误路径无头 → 现在有）；正常前端（同源请求带
  `same-origin`）与非浏览器客户端（无该头）行为不变；
- 部署：无迁移、无新端口/env；随下次 api 镜像重建生效（部署由主线程统一执行，本 change 不触碰生产）。
