# Change: feat-auth-worker-introspect

## Why

Owner 架构把 hive 的四个服务面并列点名：`hive.fde2e.com`（总后台/登录域）、
`auth.worker.fde2e.com`（认证核心）、`site.worker`、`webrtc.worker`、`tunnel.worker`。
其中三项 worker 面已上真，唯有 **auth worker 面缺失**——site/tunnel/webrtc 等 worker
在服务间互联时无法向 hive 核验「某会话对应哪个账号、具备哪些能力」，只能各自解析
cookie 或依赖 hive 的 `/api/*`（不是服务间契约，且会把产品面暴露给 worker）。

本 change 补齐第四个服务面：**认证引擎（better-auth 1.7.18）继续内嵌 hive API，
auth worker 面＝一个受服务令牌保护的「会话/账号核验」薄封装 API ＋独立 vhost**。
site/tunnel/webrtc 等 worker 用既有 HMAC 服务签名携带调用方 Cookie 调用
`POST /v1/introspect`，拿到账号快照与有效能力集，实现 worker 网络互联互认。

边界纪律（Owner 2026-11-10 任务口径）：

- **不抽容器**：引擎仍在 hive API 进程内（抽取是将来出现第二消费者时的动作）。
- **不做 SSO/登录域**：登录/注册/改密/会话签发仍只在 `hive.fde2e.com`；auth worker
  不签发、不刷新、不注销会话，只做**只读核验**。
- 不新增端口/容器：auth.worker vhost 反代同一 `127.0.0.1:8804`（`fde2e-hive-api`）。

## What Changes

- **新增 API 路由 `apps/api/src/http/routes/authWorker.ts`**（挂载于 hive API 根路径）：
  - `GET /v1/healthz`（公开）：DB 探活（`SELECT 1`），`{ok:true}` / 503 `{ok:false}`；
    与 hive `/healthz`（进程探活）语义独立。
  - `POST /v1/introspect`（服务令牌）：
    1. 按 IP 限流 60/min（独立桶，429 + `Retry-After`）；
    2. 验 HMAC 服务签名（`x-hive-ts`/`x-hive-sign`，覆盖 method/path/body hash，±5min），
       失败 401 `E_SERVICE_AUTH`；`SERVICE_SECRET` 缺失 503（不静默放开）；
    3. 取调用方 `Cookie` 头走引擎 `getSession`；无/过期/已吊销会话 401 `E_INVALID_SESSION`；
    4. 从 `user` 表与 `account_capabilities` 取账号附加字段与**有效能力集**（子账号含父账号
       继承），返回 `{ok, account, session:{expiresAt}}`；`banned=true` 用 **200 + 标志**
       返回（消费方决策），`mustChangePassword=true` 同样 200 返回（不设强改密门）。
  - 不在该路由做 Origin/Referer 校验（服务调用无浏览器 Origin），但**必须验签**；
    该路由的 `Cookie`/签名/body 一律不落日志。
- **配置**：`AppConfig.rateLimits` 新增 `authIntrospectPerIp`（60/min）；复用既有
  `SERVICE_SECRET`（已在 config 与生产 env）。
- **测试** `apps/api/test/auth-worker.test.ts`（真 PG）：签名正确 + 有效会话快照全字段；
  签名错/过期/body 篡改/缺头 → 401；无 Cookie → 401；改密后旧会话 → 401；
  banned 账号 → 200 且 `banned=true`；限流第 61 次 429；明文 token 不进响应/日志；
  独立 auth-worker app 上 `/api/*` → 404。
- **vhost 资产** `deploy/hive/nginx/auth.worker.fde2e.com.conf`：80→301；443 仅暴露
  `= /v1/healthz`（GET/HEAD，其余 405）与 `^~ /v1/`（POST 放行给 introspect，
  Host/Cookie/body 透传，timeout 10s），其余路径 404；证书复用 `*.worker.fde2e.com`。
- **部署资产同步**：`deploy/hive/deploy.sh` 健康断言增加 `auth.worker`（宿主回环
  `127.0.0.1:8804/v1/healthz`）；`deploy/hive/README.md` 的 vhost 安装清单、上线 smoke、
  健康语义与内存清单同步。
- **规格**：新增 `openspec/specs/auth-worker` 能力（归档后），本 change 完成后归档。

## Impact

- 仅 `fde2e-hive-v0` 本仓：API 路由/配置/测试/部署资产/openspec。**不改**其它 worker
  代码、不改其它工作树、不动生产服务器（主线程统一部署）、不动 13600–13799 端口段。
- 无新增外部端口、无新增容器、无新增第三方依赖、无 DB 迁移（只读 `user`/`session`/
  `account_capabilities`）。
- 运行期无新增秘密：复用既有 `SERVICE_SECRET`。
- 兼容性：hive `/api/*` 与既有 worker API 契约不变；`/v1/*` 为新增命名空间，
  与 hive vhost 不冲突（hive vhost 只代理 `/api/`、`/healthz` 与 SPA 回退）。

## Non-Goals

- **不抽认证容器**（`auth.worker` 不是独立进程/镜像；引擎仍在 hive API 内）。
- 不做 SSO、跨域单点登录、第三方/OIDC/邮箱手机认证。
- 不做用户登录域（`auth.worker` 不承载登录/注册/改密/登出/会话增删）。
- 不做 session token 的自解析/自比对（必须走引擎 `getSession`），不引入 cookie 缓存。
- 不做管理面（账号封禁/能力授予仍走 `hive.fde2e.com/api/admin`）。
- 不做公网浏览器直接调用的 CORS 契约（纯服务间调用；跨源 Origin 校验不适用）。
- 不做 Prometheus/告警；不做 introspect 成功事件的审计表（本期只保证失败可观测且
  不含明文；是否落审计事件由消费方/后续 change 决定）。
- 不做生产部署（本次只交付代码/测试/vhost 资产/文档，部署由主线程统一执行）。
