# Design: feat-auth-worker-introspect

## 0. 结论与边界

一条短纵线：**worker（site/tunnel/webrtc）→ HMAC 服务签名 + 调用方 Cookie →
`auth.worker.fde2e.com/v1/introspect` → 引擎 `getSession` → 账号快照 + 有效能力集**。

- **引擎不搬家**：better-auth 仍在 `apps/api` 进程内（同一 PG 连接池、同一
  `BETTER_AUTH_SECRET`、同一 `user`/`session`/`account` 表）。auth worker 面只是
  hive API 新增的 `/v1/*` 路由＋一个独立 vhost，**不是新容器/新进程**。
- **只读核验**：auth worker 不签发/刷新/注销会话，不写库、不落审计表；
  `introspect` 是服务间只读查询。
- **会话真值只走引擎**：调用方 Cookie 原样交给 `auth.api.getSession({ headers })`；
  本 change **禁止**自行解析/比对 session token，也不启用 cookie 缓存（引擎配置
  `cookieCache.enabled=false` 保持不变，吊销即时生效）。
- **认证边界**：`hive.fde2e.com` 的引擎原生端点（`/api/auth/*` 之外的 better-auth
  原生 handler）仍不公网；`auth.worker` vhost 只放行 `/v1/healthz` 与 `/v1/*`，
  `/api/*` 在该域 404。
- **价格永不入 schema**：快照只含身份/能力，无套餐、金额、计费字段。

## 1. 端点契约

### 1.1 `GET /v1/healthz`（公开）

- 语义：auth worker 面的**依赖探活**（DB 可用性），与 hive `/healthz`（仅进程）独立。
- 成功：`200 {"ok":true}`；DB 不可用：`503 {"ok":false}`（不泄漏错误细节）。
- vhost 只允许 GET/HEAD，其它方法 405（由 OpenResty 层拒绝）。

### 1.2 `POST /v1/introspect`（服务令牌）

请求（无 body；签名覆盖空 body 的 sha256）：

```http
POST /v1/introspect HTTP/1.1
Host: auth.worker.fde2e.com
x-hive-ts: 1762732800000
x-hive-sign: <HMAC-SHA256(SERVICE_SECRET, signing string) hex>
Cookie: hive.session_token=...
```

签名规范复用 `packages/shared/src/service-auth.ts`（`SERVICE_SIGNATURE_VERSION=v1`）：

```
signing string = v1\n<METHOD>\n<PATH_WITH_QUERY>\n<timestampMs>\n<sha256(body)hex>
```

时间窗 ±300s；签名/时间戳/body 任一不符 401；服务端常量时间比较。**body 可空但
必须按空串参与签名**（消费方用 `signServiceRequest` 时不传 body 即可）。

成功（200）：

```json
{
  "ok": true,
  "account": {
    "id": "user_...",
    "username": "alice",
    "displayName": "Alice",
    "kind": "personal",
    "parentAccountId": null,
    "status": "active",
    "banned": false,
    "mustChangePassword": false,
    "createdVia": "open",
    "capabilities": ["domain.apply", "tunnel.apply"]
  },
  "session": { "expiresAt": "2026-12-10T00:00:00.000Z" }
}
```

字段语义：

| 字段 | 来源/语义 |
|---|---|
| `id` | `user.id`（引擎主键，text） |
| `username` | `user.username`（小写、不可改；可能为 null） |
| `displayName` | `user.name`（缺失回退 username） |
| `kind` | `user.kind`（`personal`/`sub`，缺省 `personal`） |
| `parentAccountId` | 子账号父 id；主账号 null |
| `status` | 派生：`banned` 为真 → `"banned"`，否则 `"active"` |
| `banned` | **有效封禁**（`banned=true` 且 `banExpires` 未过期；已过期视为解禁，与既有 `isSessionBanned` 一致） |
| `mustChangePassword` | `user.mustChangePassword`（首登强改密账号返回 true） |
| `createdVia` | `open`/`invite`/`internal`（注册域旗标） |
| `capabilities` | **有效能力集**（`listEffectiveCapabilities`：子账号＝父∪自身，自身同名覆盖；只含未过期行），去重后按字典序 |
| `session.expiresAt` | 引擎会话绝对到期时间（ISO 字符串） |

**banned 语义**：`banned=true` 的账号**仍返回 200 + `banned:true` + `status:"banned"`**，
让消费方自行决策（拒绝/降级/只读）；不在此端点直接 401——与 hive 登录面
（`E_ACCOUNT_BANNED` 401）刻意区分：introspect 是「事实查询」而非「放行门」。

**强改密语义**：`mustChangePassword=true` 同样 200 返回（不套 hive 的强改密门）；
消费方若把会话用于业务动作，应自行要求先改密。

错误信封（与 hive 既有契约一致，`{code, message}`，可带 `reason`）：

| 状态 | code | 触发 |
|---|---|---|
| 401 | `E_SERVICE_AUTH` | 缺 `x-hive-ts`/`x-hive-sign`、时间戳非法/超窗、body 篡改、签名不符 |
| 401 | `E_INVALID_SESSION` | 无 Cookie、会话不存在/已过期/已被吊销（改密/登出/封禁删除）、账号行不存在 |
| 429 | `E_RATE_LIMITED` | 超 IP 60/min（带 `Retry-After` 秒） |
| 503 | `E_UNAVAILABLE` | `SERVICE_SECRET` 未配置（明确未配置，不静默放开） |
| 500/503 | `E_INTERNAL`/`E_UNAVAILABLE` | 未预期异常/瞬态 DB 故障（复用 hive 统一 onError） |

`reason` 只使用签名库的枚举（`missing_headers`/`bad_timestamp`/`expired`/`bad_signature`），
不含时间戳/签名/Cookie 明文。

## 2. 处理顺序与安全护栏

1. **限流优先**（最便宜、最先）：`auth:introspect:ip:<ip>` 独立桶 60/min；
   IP 取 `clientIp(c, config)`（生产 `TRUST_PROXY=true` → XFF 最后一段）。
   超限直接 429，不消耗 DB/引擎资源。IP 解析不出时统一落 `unknown` 桶（轮换畸形值
   不能换新桶）。
2. **验签**：`SERVICE_SECRET` 缺失 → 503；`verifyServiceRequest` 失败 → 401
   `E_SERVICE_AUTH`。读原始 body 的 clone 参与签名，不影响后续处理。
3. **取 Cookie**：只取 `Cookie` 请求头；**不解析 token、不比对、不打印**。
4. **引擎核验**：构造仅含 `cookie` 的 `Headers` 传给 `auth.api.getSession`；
   不带 Host/Origin，避免动态 baseURL/Host 白名单对服务调用产生耦合。
5. **账号/能力读库**：`getAccountById(pool, session.user.id)`（`user` 表权威）；
   账号不存在 → 401 `E_INVALID_SESSION`；`listEffectiveCapabilities` 取能力。
6. **响应**：只含上表字段；绝不回显 session token / cookie / 签名。

### 2.1 Origin 校验不适用

`/api/*` 的 `originCheck` 是浏览器 CSRF 防线；auth worker 是**纯服务间调用**（无浏览器
Origin，且已有更强 HMAC 签名绑定 method/path/body/时间），因此 `/v1/*` 不挂
`originCheck`。安全等价性：无 `SERVICE_SECRET` 无法构造有效签名；即使浏览器跨源调用，
也必须先持有服务密钥才能通过验签。

### 2.2 日志纪律

- 正常请求不记录 cookie/body/签名/ts。
- 验签失败只允许记录 `reason` 与 `ip`（可选），**不记录**原始头值。
- 复用 hive 统一 `onError`：未预期异常只打印 Error 对象（不含请求体/凭据）。

## 3. 代码落位

```
apps/api/src/http/routes/authWorker.ts   # createAuthWorkerApp(deps) → /v1/healthz + /v1/introspect
apps/api/src/http/app.ts                 # app.route("/", createAuthWorkerApp(deps))  ← 与既有 /api/* 并存
apps/api/src/config.ts                   # rateLimits.authIntrospectPerIp = 60/min
apps/api/src/http/errors.ts              # + E_SERVICE_AUTH / E_INVALID_SESSION
apps/api/test/auth-worker.test.ts        # 真 PG 全场景
apps/api/test/helpers.ts                 # testConfig 的 rateLimits 增补 authIntrospectPerIp
deploy/hive/nginx/auth.worker.fde2e.com.conf
deploy/hive/deploy.sh                    # smoke 增 auth.worker /v1/healthz
deploy/hive/README.md                    # 拓扑/vhost 表/smoke/健康语义/内存清单
```

路由模块同时导出**独立 app**（`createAuthWorkerApp`）：便于测试断言「该 app 上
`/api/*` 为 404」，也保证「auth worker 面」与 hive 产品面（`/api/*`）在代码结构上可分离。
主 app 以 `route("/", …)` 合并；Hono 的路径拼接对 `"/"` 前缀是恒等的（`mergePath`）。

## 4. 测试矩阵（真 PG；隔离库名 `hive_test_auth`）

| # | 场景 | 断言 |
|---|---|---|
| 1 | 健康 | `GET /v1/healthz` → 200 `{ok:true}` |
| 2 | 正签 + 有效会话 | 200；`account` 全字段（id/username/displayName/kind/parentAccountId/status/banned/mustChangePassword/createdVia/capabilities）；`session.expiresAt` 可解析 |
| 3 | 能力集 | 授予 capability 后出现在 `capabilities`；子账号继承父能力（有效集语义） |
| 4 | 签名错 | 401 `E_SERVICE_AUTH` |
| 5 | 过期时间戳（-10min） | 401 `E_SERVICE_AUTH`，`reason=expired` |
| 6 | body 篡改 | 401 `E_SERVICE_AUTH` |
| 7 | 缺签名头 | 401 `E_SERVICE_AUTH` |
| 8 | 无 Cookie | 401 `E_INVALID_SESSION` |
| 9 | 改密吊销后旧会话 | 401 `E_INVALID_SESSION`（引擎 `getSession` 为 null） |
| 10 | banned 账号（会话行仍存在） | 200；`banned=true`、`status="banned"` |
| 11 | 限流 | 第 61 次（同 IP）429 + `Retry-After` |
| 12 | 明文不外泄 | 响应 JSON 与拦截的 console 输出均不含 session token |
| 13 | 面隔离 | 独立 auth-worker app 上 `GET /api/auth/me` → 404 |

测试隔离：全部命令显式 `TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_test_auth`，
由 global-setup 自建库并迁移；不与默认 `hive_test`（另一并行任务线）互相清表。

## 5. vhost 设计

```nginx
server { listen 80; server_name auth.worker.fde2e.com; return 301 https://$host$request_uri; }

server {
  listen 443 ssl http2;
  server_name auth.worker.fde2e.com;
  ssl_certificate     /www/worker/_ssl/fullchain.pem;   # *.worker.fde2e.com（DNS-01）
  ssl_certificate_key /www/worker/_ssl/privkey.pem;

  location = /v1/healthz {
      if ($request_method !~ ^(GET|HEAD)$) { return 405; }
      proxy_pass http://127.0.0.1:8804/v1/healthz;
      proxy_http_version 1.1;
      proxy_set_header Host $host;
      proxy_set_header X-Real-IP $remote_addr;
      proxy_connect_timeout 3s;
      proxy_read_timeout 10s;
      add_header Cache-Control "no-store" always;
  }

  location ^~ /v1/ {
      proxy_pass http://127.0.0.1:8804;   # 原始 URI/Cookie/body 透传
      proxy_http_version 1.1;
      proxy_set_header Host $host;
      proxy_set_header X-Real-IP $remote_addr;
      proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
      proxy_set_header X-Forwarded-Proto https;
      proxy_connect_timeout 3s;
      proxy_read_timeout 10s;
      proxy_send_timeout 10s;
      add_header Cache-Control "no-store" always;
  }

  location / { return 404; }
}
```

- 无 `client_max_body_size` 放宽（introspect 无 body；默认限制足够并更安全）。
- `/api/*`、`/healthz`、SPA 路径均落 `location /` → 404（该域不暴露产品面）。
- `X-Forwarded-For` 透传以配合 API 侧 `TRUST_PROXY=true` 的限流分桶（取末段）。

## 6. 部署清单（主线程执行）

1. 服务器安装 vhost：
   `sudo install -m 644 nginx/auth.worker.fde2e.com.conf <OPENRESTY_CONF_DIR>/conf.d/`
   → `nginx -t` → `reload`。
2. **需要重建 api 镜像**（新增 `/v1/*` 路由）：`bash deploy/hive/deploy.sh`（默认重建全部
   镜像；`--skip-images` 不适用于本 change 的首次上线）。
3. 无需新环境变量（复用 `SERVICE_SECRET`，`.env` 已存在）；无需迁移；无需新端口/容器。
4. 验收：
   - `curl -fsS https://auth.worker.fde2e.com/v1/healthz` → `{"ok":true}`
   - `curl -i -X POST https://auth.worker.fde2e.com/v1/introspect` → 401 `E_SERVICE_AUTH`
   - `curl -i https://auth.worker.fde2e.com/api/auth/me` → 404
   - `curl -i -X DELETE https://auth.worker.fde2e.com/v1/healthz` → 405
5. 回滚：还原 `conf.d/auth.worker.fde2e.com.conf.bak-*` → reload；镜像回退上一 tag。

## 7. 待决/后续（不在本 change）

- 第二消费者出现时再评估「认证引擎抽容器」；本 change 保持 `auth/` 模块边界独立
  （design §7 既有约定），未来整体平移即可。
- auth worker 的 `/v1/admin/*` 管理面、审计事件、Prometheus 指标：另立 change。
- 消费方（site/tunnel/webrtc）接入 introspect 的具体调用点：各自 change 落地；
  本 change 只提供契约与测试证据。
