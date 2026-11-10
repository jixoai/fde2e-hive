# Tasks: feat-auth-worker-introspect

> 工作流：COMPACT-WORKFLOW＋子代理交叉复核（本项目禁用 Codex）。
> 规格单源＝design.md；一切产出走 openspec 验收。
> 测试隔离：全部测试/联调命令显式 `TEST_DATABASE_URL=.../hive_test_auth`（不与并行任务线共用库）。

## T1 · 规格与配置

- [x] **T1.1 openspec change**：proposal/design/tasks/specs（本目录）齐备；
  `openspec validate feat-auth-worker-introspect --strict` 通过（0 警告）。
- [x] **T1.2 配置**：`AppConfig.rateLimits.authIntrospectPerIp = 60/min`；测试 helper
  同步（`apps/api/test/helpers.ts` 的 testConfig）。
  - 验收：`pnpm -r typecheck` 0 错；既有用例不受影响。
- [x] **T1.3 错误码**：`ErrorCodes` 增 `E_SERVICE_AUTH` / `E_INVALID_SESSION`。
  - 验收：错误信封与既有 `{code,message}` 契约一致（design §1.2）。

## T2 · auth worker 路由

- [x] **T2.1 `GET /v1/healthz`**：DB 探活 `SELECT 1`；200 `{ok:true}` / 503 `{ok:false}`；
  错误细节不外泄（独立 app 与主 app 均已挂载）。
- [x] **T2.2 `POST /v1/introspect`**：顺序＝限流（IP 60/min，429+Retry-After）→
  验签（`SERVICE_SECRET` 缺 503；失败 401 `E_SERVICE_AUTH`）→ Cookie 走引擎
  `getSession`（无/过期/吊销 401 `E_INVALID_SESSION`）→ `user` 表 + 有效能力集 →
  200 快照（`banned`/`mustChangePassword` 只作标志返回）。
  - 验收：响应字段与 design §1.2 一致；Cookie/签名/body 不落日志（专项断言 + 真 curl 日志 grep 0 命中）。
- [x] **T2.3 装配**：`createAuthWorkerApp(deps)` 独立导出＋主 app `route("/", …)` 合并；
  该 app 上 `/api/*` 404；统一异常出口抽为 `http/errorHandler.ts` 供两处共用。
  - 验收：主 app `/v1/healthz`、`/v1/introspect` 可达；独立 app 无 `/api/*`（测试 T3.6）。

## T3 · 测试（真 PG，库名 hive_test_auth）

- [x] **T3.1 正常路径**：正签＋有效会话 → 200 全字段；能力集（含子账号继承）。
- [x] **T3.2 签名负例**：签名错/过期 ts/body 篡改/缺头 → 401 `E_SERVICE_AUTH`；
  `SERVICE_SECRET` 缺失 → 503（配置注入）。
- [x] **T3.3 会话负例**：无 Cookie/伪造 Cookie → 401；改密吊销旧会话 → 401；
  banned（会话行仍在）→ 200 + `banned=true` + `status:"banned"`。
- [x] **T3.4 限流**：同 IP 第 61 次 → 429 + `Retry-After`。
- [x] **T3.5 不外泄**：响应 JSON 与 console 输出不含 session token 明文。
- [x] **T3.6 面隔离**：独立 auth-worker app `GET /api/auth/me` → 404、`/healthz` → 404。
  - 验收：`TEST_DATABASE_URL=…/hive_test_auth pnpm --filter @fde2e-hive/api test` →
    25 文件 123 用例全绿（新增 15 例 + 既有 108 例零回归）。

## T4 · vhost 与部署资产

- [x] **T4.1 `deploy/hive/nginx/auth.worker.fde2e.com.conf`**：80→301；443 仅
  `= /v1/healthz`（GET/HEAD 否则 405）与 `^~ /v1/`（POST 放行、Host/Cookie/body 透传、
  timeout 10s）；其余 404；证书 `*.worker.fde2e.com`。
  - 验收：nginx:alpine `nginx -t` syntax ok；容器化路由对拍（见 T5.3 证据）。
- [x] **T4.2 deploy.sh**：健康断言清单增 `http://127.0.0.1:8804/v1/healthz`。
- [x] **T4.3 README**：拓扑图、§3 DNS、§4 vhost 安装表（补齐 site/tunnel/auth.worker 行）、
  §6 smoke、§9 健康语义与日志纪律、§11 S6d 交付注记同步；注明「重建 api 镜像；
  无新端口/新 env/无迁移」。

## T5 · 本地验证

- [x] **T5.1 单测**：`TEST_DATABASE_URL=…/hive_test_auth pnpm --filter @fde2e-hive/api test`
  → 123/123 全绿。
- [x] **T5.2 静态门**：`pnpm -r typecheck` 全包 0 错；`pnpm lint`（root 脚本＝
  `vp lint --deny-warnings`）0 warnings 0 errors；`pnpm --filter @fde2e-hive/web build` 成功。
- [x] **T5.3 真 curl 链**（隔离 PG `hive_test_authe2e` + 真 api 实例 PORT=15433）：
  注册/登录真 cookie → 独立实现（python hmac+sha256）签名
  `POST /v1/introspect` → 200 全字段（含能力回声 `tunnel.apply`）；篡改签名/缺头 → 401
  `E_SERVICE_AUTH`；过期 ts(-10min) → 401 `expired`；无 Cookie → 401 `E_INVALID_SESSION`；
  `/v1/healthz` → 200；token 在响应与进程日志 0 命中。
  vhost 容器对拍（nginx:alpine，派生副本仅替换反代目标）：`/v1/healthz` 200、
  `/api/auth/me` 404、`/healthz` 404、`DELETE /v1/healthz` 405、`/v1/unknown` 404、
  80→301；经 vhost 的正签 introspect 200（Host/Cookie 透传）。
  进程回收：api PID 86533 已退出、smoke nginx 容器 0 残留、`pgrep` 无残留 api、smoke 库已删。

## T6 · 归档与合并

- [x] **T6.1 archive**：`openspec archive feat-auth-worker-introspect` →
  `openspec/changes/archive/2026-11-10-feat-auth-worker-introspect/`；
  `openspec/specs/auth-worker/spec.md` 生成。
- [x] **T6.2 rebase + ff 合并**：`git fetch origin && git rebase origin/main`（冲突保双方）→
  ff 合并到 `main` 并 push（合并哈希见交付回报）。
- [x] **T6.3 生产部署清单**回报主线程（vhost 安装＋重建 api 镜像；不代部署）。

## 非目标提醒（防蔓延）

- 不抽认证容器；不做 SSO/登录域；不解析 session token；不做管理面；
  不做 CORS 浏览器契约；不新增端口/容器/迁移/秘密；不代做生产部署。
