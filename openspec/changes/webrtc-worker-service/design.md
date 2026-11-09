# Design: webrtc-worker-service

## 0. 结论与拓扑

```
                    ┌─────────────────────────────── fde2e-cloud ───────────────────────────────┐
 服务调用方          │                                                                            │
 (hive / omni)       │   OpenResty 443                                                            │
   │  HMAC 服务令牌  │   ├─ webrtc.worker.fde2e.com  ──► 127.0.0.1:15450  apps/webrtc-worker      │
   └────────────────►│   │     /v1/turn-credentials, /v1/admin/*, /healthz                        │
                     │   └─ webrtc.fde2e.com                                                      │
                     │         /v1/ice ──► worker（失败回退静态 STUN JSON）                       │
                     │                                                                            │
 浏览器/桌面端        │   媒体面直连（不经 OpenResty）：                                            │
   ├─ STUN 3478/udp ─►│   coturn-webrtc-stun（一期，STUN-only，独立栈）                            │
   └─ TURN 3479/udp ─►│   coturn-webrtc-turn（本 change，--use-auth-secret，relay 49310-49350）    │
                     │        ▲ 凭证由 worker 用同一 TURN_SECRET 签发                             │
                     └────────────────────────────────────────────────────────────────────────────┘
```

- 控制面与数据面分离：worker 只签发凭证/记账，不转发媒体；TURN 媒体直连 coturn。
- **三套 TURN/STUN 完全隔离**（不同栈、不同端口、不同 secret、不同故障域）：

| 实例 | 监听 | relay | 鉴权 | 归属 |
|---|---|---|---|---|
| `coturn-webrtc-stun`（一期） | 3478/udp+tcp | 无 | `--stun-only --no-auth` | 一期 |
| `coturn`（omni 内部） | 3480/udp+tcp | 49210-49250/udp | `use-auth-secret` + omni 本地 `TURN_SECRET` | omni |
| `coturn-webrtc-turn`（本 change） | **3479/udp+tcp** | **49310-49350/udp** | `use-auth-secret` + worker 签发 | 公共 TURN |

## 1. 决策摘要

| 决策 | 取舍与理由 |
|---|---|
| worker 作为**独立 app**（`apps/webrtc-worker`）而非 hive API 路由 | 凭证面与媒体面同生命周期、可独立部署/扩缩/限流；hive API 不承担公共媒体凭证职责；仍同 workspace、同 PG、同迁移链 |
| 共享 hive PostgreSQL（迁移 0003） | 配额/审计需事务化；不引入新存储组件；表前缀/事件域独立，不与账户表耦合 |
| 服务令牌＝**HMAC-SHA256 请求签名**（非静态 Bearer） | 抗重放、绑定方法/路径/请求体；`SERVICE_SECRET` 只存服务端；与未来 hive/site/other worker 的统一签名规范一致（design §2 为规范单源） |
| 凭证算法＝coturn REST（`use-auth-secret`） | 无状态、coturn 即时校验、无需同步账号表；与 omni 现行实现数学一致 |
| 日额度＝**滚动 24h** 而非自然日 | 防「跨零点双倍额度」突发；`Retry-After` 可精确到最早一笔滑出窗口 |
| 封禁只阻断**新签发** | coturn REST 凭证在 TTL 内无法提前吊销；TTL 默认 1h 即最大暴露窗口；文档明确 |
| `/v1/ice` 无鉴权仅 STUN | 保持一期契约与缓存语义；凭证必须显式带服务令牌，绝不匿名下发 TURN |
| worker 不可用时 `/v1/ice` 回退静态 STUN | 控制面故障不放大为「ICE 完全不可用」；客户端零变更 |
| 观测＝`webrtc_events` + 管理 JSON API | 本期不引入 Prometheus；审计/用量同表可查询，后续导出另立 |

## 2. 服务令牌签名规范（规范单源）

所有服务间调用（hive / omni / 未来的 site.worker 等）MUST 使用同一签名规范。
`SERVICE_SECRET` 为 ≥32 字符高熵随机串，双方经环境注入，**禁止**出现在仓库、日志、
响应或前端。

### 2.1 请求头

| Header | 必填 | 规范 |
|---|---|---|
| `X-FDE2E-Service` | 是 | 调用方服务标识，`^[a-z][a-z0-9._-]{1,31}$`（如 `hive`、`omni`） |
| `X-FDE2E-Timestamp` | 是 | Unix 秒（十进制字符串）；与服务器时间偏差 MUST ≤ 300s（可配 30..900） |
| `X-FDE2E-Nonce` | 是 | `^[A-Za-z0-9_-]{16,64}$`；同一服务在重放窗口内不得复用 |
| `X-FDE2E-Signature` | 是 | 小写十六进制 HMAC-SHA256（64 字符） |

### 2.2 规范化字符串（canonical string）

按下列顺序以 **LF（`\n`）** 连接，UTF-8 编码：

```
<HTTP_METHOD>\n
<PATH_WITH_QUERY>\n
<TIMESTAMP>\n
<NONCE>\n
<BODY_SHA256_HEX>\n
<SERVICE_ID>
```

- `HTTP_METHOD`：大写（`GET` / `POST` / `PUT`）。
- `PATH_WITH_QUERY`：请求行中的 path + `?query` **逐字**（含原始顺序与编码，不含 scheme/host）。
- `BODY_SHA256_HEX`：原始请求体字节的 SHA-256 十六进制小写；空体＝
  `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`。
- 签名：`hex(HMAC-SHA256(SERVICE_SECRET, canonical))`。
- 校验使用**常量时间比较**；任一头缺失/畸形/签名错误/时间窗越界/nonce 重放 → `401`，
  绝不静默降级为匿名。

### 2.3 重放与窗口

- 时间窗默认 ±300s（`SERVICE_SIGNATURE_WINDOW_SECONDS`）。
- nonce 去重缓存保留 `2 × 窗口`（默认 600s），容量上限 10 万条，过期即清；
  **本期为单进程内存缓存**（多实例部署时需改共享存储，记入运维注意）。
- 拒绝原因通过 `extra.reason` 返回（`missing | invalid | timestamp_out_of_window | nonce_replayed`），
  便于调用方排障；响应**不**回显签名/密钥。

### 2.4 测试向量（实现必须逐字通过）

```
SERVICE_SECRET = hive-test-service-secret-0123456789abcdef
METHOD         = POST
PATH           = /v1/turn-credentials?account=u_demo
TIMESTAMP      = 1760000000
NONCE          = abcdef0123456789
BODY           = {"account":"u_demo"}
BODY_SHA256    = 2fb5853d2582486ce4bbf66eca3060a0efa57a333db9eb543689ee331242f6e1
CANONICAL      = POST\n/v1/turn-credentials?account=u_demo\n1760000000\nabcdef0123456789\n2fb5853d2582486ce4bbf66eca3060a0efa57a333db9eb543689ee331242f6e1\nwebrtc-test
SIGNATURE      = 0c8e9d8af66ef536d4862aa4f5c654700d64ec1612d4f0175acb15695351de8b
```

> 该 secret 为**测试向量专用假值**；生产 `SERVICE_SECRET` 由部署方生成，禁止使用本值。

## 3. 数据模型（迁移 0004）

```sql
-- 0004_webrtc_worker.sql — WebRTC 二期控制面（价格永不入 schema；时间一律 timestamptz）

CREATE TABLE usage_quotas (                    -- 每账号（含子账号）配额与封禁态
  account_id       text PRIMARY KEY,
  concurrent_limit integer NOT NULL DEFAULT 8 CHECK (concurrent_limit >= 0),
  daily_limit      integer NOT NULL DEFAULT 200 CHECK (daily_limit >= 0),
  banned_at        timestamptz,
  ban_reason       text,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE turn_credentials (                -- 签发事实（只存 username/时间，不存密码）
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id text NOT NULL,
  sub        text NOT NULL,
  username   text NOT NULL,
  expires_at timestamptz NOT NULL,
  issued_at  timestamptz NOT NULL DEFAULT now(),
  issued_by  text NOT NULL,                    -- 调用方 service id
  via        text NOT NULL DEFAULT 'api',      -- api | ice
  ip         inet
);
CREATE INDEX turn_credentials_account_active_idx ON turn_credentials (account_id, expires_at DESC);
CREATE INDEX turn_credentials_account_issued_idx ON turn_credentials (account_id, issued_at DESC);
CREATE INDEX turn_credentials_expires_idx ON turn_credentials (expires_at);

CREATE TABLE webrtc_events (                   -- 审计 + 用量观测（append-only）
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  type       text NOT NULL,
  account_id text,
  service    text,
  ip         inet,
  meta       jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webrtc_events_type_time_idx ON webrtc_events (type, created_at DESC);
CREATE INDEX webrtc_events_account_time_idx ON webrtc_events (account_id, created_at DESC);
```

- `account_id` / `sub` 为**不透明文本**（hive 的 `user.id`；子账号 `user.id`）——
  worker 不建跨服务外键，避免与账户 schema 耦合。
- `turn_credentials.username` 即 `expiry:sub`（非秘密）；**密码永不落库、永不写日志**。
- 事件类型：`turn.credential.issue`、`turn.credential.denied`、`turn.quota.update`、
  `turn.account.ban`、`turn.account.unban`。签名失败不落库（防攻击者刷表），只记进程日志。
- 保留策略：签发时顺带清理该账号 `expires_at < now() - interval '30 days'` 的旧行；
  全局归档/导出另立。

## 4. 凭证算法与配额事务

### 4.1 凭证算法（与 coturn `--use-auth-secret` 一致）

```
expiresAt = floor(now_ms / 1000) + ttlSeconds
username  = `${expiresAt}:${sub}`
password  = base64(HMAC-SHA1(TURN_SECRET, username))
```

- `sub` 默认＝`account`；调用方可传更细的子账号标识（如 `omni-<profileId>`）。
- 约束：`account` / `sub` 均为 `^[A-Za-z0-9._-]{1,64}$`（排除 `:`，避免 username 歧义）。
- `ttlSeconds` 范围 300..86400，缺省 `TURN_TTL_SECONDS=3600`；越界 400。
- coturn 只读取 username 中 `:` 前的 expiry 并校验 HMAC；同秒同 sub 的重复签发会得到
  相同 username/password（幂等），不视为错误。

### 4.2 配额

- **并发额度**：`count(turn_credentials WHERE account_id=$1 AND expires_at > now())`。
- **日额度**：`count(turn_credentials WHERE account_id=$1 AND issued_at > now() - interval '24 hours')`。
- 默认并发 8、日额度 200（`TURN_DEFAULT_CONCURRENT_LIMIT` / `TURN_DEFAULT_DAILY_LIMIT`）；
  单账号覆盖写 `usage_quotas`。
- 超额：`429`，`Retry-After` ＝
  - 并发：`max(1, ceil(min(expires_at) - now()))`；
  - 日额度：`max(1, ceil(oldest_issued_at + 24h - now()))`。

### 4.3 签发事务（串行化，防并发绕额）

1. `INSERT INTO usage_quotas (account_id) VALUES ($1) ON CONFLICT DO NOTHING`；
2. `SELECT ... FROM usage_quotas WHERE account_id=$1 FOR UPDATE`（同账号签发串行）；
3. 封禁 → 回滚，`403 E_TURN_BANNED`；
4. 并发/日额度检查 → 超额回滚，`429`；
5. `INSERT INTO turn_credentials ...`；
6. `INSERT INTO webrtc_events (type='turn.credential.issue', meta={expiresAt,sub,via,ttlSeconds})`
   —— **同事务、fail-closed**：审计写不进去则整个签发失败，绝不返回未审计凭证；
7. `COMMIT`。

拒绝（封禁/超额）在事务回滚后**另写** `turn.credential.denied`（best-effort，失败只告警，
不把 429/403 变成 500）。拒绝事件 `meta.reason` = `banned | concurrent_quota | daily_quota`。

## 5. API 契约

Base：`https://webrtc.worker.fde2e.com`（本地 `127.0.0.1:15450`）。
统一错误体：`{ code, message, ...extra }`；`code` 机器可读。

### 5.1 `POST /v1/turn-credentials`（服务令牌）

请求：

```json
{ "account": "u_abc", "sub": "sub_01", "ttlSeconds": 3600, "via": "omni" }
```

- `account` 必填；`sub` / `ttlSeconds` / `via` 可选（`via` ≤32 字符，默认 `api`）。
- 响应 `200`：

```json
{
  "username": "1760003600:sub_01",
  "credential": "<base64>",
  "expiresAt": "2026-11-09T12:00:00.000Z",
  "ttlSeconds": 3600,
  "iceServers": [
    { "urls": ["stun:webrtc.fde2e.com:3478"] },
    { "urls": ["turn:webrtc.fde2e.com:3479?transport=udp", "turn:webrtc.fde2e.com:3479?transport=tcp"],
      "username": "1760003600:sub_01", "credential": "<base64>" }
  ],
  "quota": { "concurrentLimit": 8, "concurrentUsed": 3, "dailyLimit": 200, "dailyUsed": 17 }
}
```

- 状态码：`200` 成功；`400 E_VALIDATION`；`401 E_SERVICE_UNAUTHENTICATED`
  （`extra.reason` 见 §2.3）；`403 E_TURN_BANNED`；`429 E_TURN_CONCURRENT_QUOTA` /
  `E_TURN_DAILY_QUOTA`（带 `Retry-After`）；`503 E_UNAVAILABLE`（DB 瞬态，带 `Retry-After: 5`）。

### 5.2 `GET /v1/ice`

- **无服务令牌头**：`200`，与一期完全一致的静态形态
  `{"iceServers":[{"urls":["stun:webrtc.fde2e.com:3478"]}]}`，
  `Cache-Control: public, max-age=300`、`Access-Control-Allow-Origin: *`。
- **携完整服务令牌 + `?account=`**：`200`，返回 §5.1 的 `iceServers`（签发并配额/审计，
  `via='ice'`），`Cache-Control: no-store`。
- **只带部分/非法服务令牌头**：`401`（存在认证意图即不得静默降级为匿名）。
- 其它：缺 `account` → `400`；封禁/配额 → `403`/`429`（同 §5.1）。
- 非 `GET`/`HEAD` → `405`。

### 5.3 `GET /healthz`

- `200`：`{"ok":true,"db":"ok","coturn":{"reachable":true,"rttMs":3}}`
- `503`：`{"ok":false,"db":"ok|error","coturn":{"reachable":false,"error":"timeout|..."}}`
- coturn 探针＝UDP STUN Binding（`TURN_PROBE_HOST`/`TURN_PROBE_PORT`，默认
  `127.0.0.1:3479`，超时 `TURN_PROBE_TIMEOUT_MS=1500`）；不读凭据、不做 Allocate、
  不占 relay 资源。响应不含任何 secret。

### 5.4 管理 API（服务令牌）

| 方法/路径 | 语义 |
|---|---|
| `GET /v1/admin/quotas/:account` | 配额 + 当前用量（并发/24h）+ 封禁态 |
| `PUT /v1/admin/quotas/:account` | `{concurrentLimit?, dailyLimit?}` 更新（1..64 / 1..10000）；审计 `turn.quota.update` |
| `POST /v1/admin/accounts/:account/ban` | `{reason?}`（≤200 字符）；审计 `turn.account.ban` |
| `POST /v1/admin/accounts/:account/unban` | 清除封禁；审计 `turn.account.unban` |
| `GET /v1/admin/usage?account=&since=&until=` | 事件聚合：`{totals:{issued,denied,activeCredentials,accounts}, byDay:[...], recent:[...]}` |
| `GET /v1/admin/credentials?account=` | 活跃凭证列表（username/expiresAt/sub/issuedAt；不含密码） |

- `since`/`until` 为 ISO 时间，缺省最近 24h；跨度 ≤31 天。
- 全部要求有效服务令牌；`account` 同样受 `^[A-Za-z0-9._-]{1,64}$` 约束。

### 5.5 公共响应头

- `Access-Control-Allow-Origin: *`（无 cookie 语义；便于 Web 客户端读取 ICE 配置），
  `OPTIONS` 返回 204 并允许 `Content-Type, X-FDE2E-*`。
- `X-Content-Type-Options: nosniff`；错误响应 `Cache-Control: no-store`。

## 6. coturn 数据面部署资产（`deploy/webrtc-worker/`）

### 6.1 栈定义

`docker-compose.yml`（独立栈 `webrtc-turn`，容器 `webrtc-turn`）：

- 镜像：`fde2e/omni-coturn:latest`（复用 omni 的 coturn + `turn-healthcheck` 镜像；
  构建命令见 README，上下文＝omni 仓 `deploy/omni`）。
- 命令（关键参数）：

```text
-n --realm=fde2e.com --server-name=webrtc-turn
--listening-port=3479 --min-port=49310 --max-port=49350
--use-auth-secret --static-auth-secret=${TURN_SECRET} --lt-cred-mech
--fingerprint --no-tls --no-multicast-peers
--total-quota=${TURN_TOTAL_QUOTA:-500} --user-quota=${TURN_USER_QUOTA:-12}
--stale-nonce=600 --external-ip=${TURN_EXTERNAL_IP}
--log-file=stdout --simple-log
```

- 端口：`3479:3479/udp`、`3479:3479/tcp`、`49310-49350:49310-49350/udp`
  （本地验证可用 `TURN_HOST_PORT=34790` 覆盖监听宿主口，relay 段不变）。
- 健康检查：

```yaml
healthcheck:
  test: ["CMD", "/usr/local/bin/turn-healthcheck"]
  interval: 30s
  timeout: 5s
  retries: 3
  start_period: 10s
environment:
  TURN_HOST: 127.0.0.1
  TURN_PORT: "3479"
  TURN_SECRET: ${TURN_SECRET}
```

（`turn-healthcheck` 无 `TURN_SECRET` 时回退静态用户；本栈只注入 secret，走与真实客户端
相同的 REST 临时凭证路径，不留静态后门用户。）

- `.env.example`：`TURN_SECRET=`（空）、`TURN_EXTERNAL_IP=`、`TURN_TOTAL_QUOTA=500`、
  `TURN_USER_QUOTA=12`、`TURN_HOST_PORT=3479`。真实 `.env` 600 权限、不入库。

### 6.2 与既有栈的隔离矩阵

| 维度 | 公共 TURN（本 change） | 一期 STUN | omni 内部 TURN |
|---|---|---|---|
| 栈/容器 | `webrtc-turn` | `webrtc-stun` | `omni` / `coturn` |
| 监听 | 3479/udp+tcp | 3478/udp+tcp | 3480/udp+tcp |
| relay | 49310-49350/udp | 无 | 49210-49250/udp |
| secret | `TURN_SECRET`（公共面） | 无 | omni 自己的 `TURN_SECRET` |
| 鉴权 | `use-auth-secret` | `--no-auth` | `use-auth-secret` |
| 探针 | TURN 模式（Allocate） | `STUN_ONLY=1` | TURN 模式 |
| 配额 | `--total-quota`/`--user-quota` + worker 账号额度 | 无 | `--total-quota=1200` |

> 三个栈互不共享 secret、端口、进程或配额；`webrtc-turn` 启动不影响 3478/3480。

### 6.3 上线步骤（README 详述）

1. DNS：`webrtc.worker` A → `${SERVER_IP}`（`webrtc` 已有）；`webrtc` 保留。
2. 证书：**两级子域 `webrtc.worker.fde2e.com` 不被 `*.fde2e.com` 覆盖**，必须签发
   精确证书（acme.sh DNS-01）或 `*.worker.fde2e.com`；未签发前可临时走
   `webrtc.fde2e.com/v1/turn-credentials`（vhost 已预留同 upstream location）。
3. SWAS 防火墙：放行 `3479/udp`、`3479/tcp`、`49310-49350/udp`。
4. 镜像：在 omni 仓构建/传送 `fde2e/omni-coturn:latest`（含 TURN 探针）。
5. 栈：rsync `deploy/webrtc-worker` → `/opt/fde2e/webrtc-worker`；写 `.env`（600）；
   `docker compose up -d`；断言 health＝healthy。
6. worker：Node 24 运行 `apps/webrtc-worker/src/index.ts`（systemd 模板见 README），
   环境文件 `/etc/fde2e/webrtc-worker.env`（600，含 `DATABASE_URL` / `SERVICE_SECRET` /
   `TURN_SECRET` / `TURN_HOST` / `TURN_PORT=3479` / `TRUST_PROXY=true`）。
7. OpenResty：部署两个 vhost 模板 → `nginx -t` → reload。
8. 验证：`/healthz` 200、匿名 `/v1/ice` 仅 STUN、签名调用签发凭证、
   `turnutils_uclient`/探针 Allocate PASS、relay 端口落 49310-49350。

### 6.4 回滚

1. 摘 `webrtc.worker.fde2e.com` vhost；`webrtc.fde2e.com` 恢复一期静态 `/v1/ice`；
2. 停 worker（systemd stop）；停 `webrtc-turn`（`docker compose down`）；
3. SWAS 删除 3479/49310-49350 规则；
4. PORT.md 对应行状态改 `released`；不影响 3478/3480 与既有业务。

## 7. OpenResty / DNS / 端口

### 7.1 `webrtc.worker.fde2e.com.conf`

- 精确 `server_name`；HTTP 301 → HTTPS；TLS 证书用**独立路径**
  `/www/alpha/_ssl/webrtc.worker.fullchain.pem` + `webrtc.worker.privkey.pem`
  （部署时放置；不要误用 `*.fde2e.com` 泛证书——两级子域不匹配）。
- `location /v1/` → `proxy_pass http://127.0.0.1:15450`；透传 `Host`、
  `X-Forwarded-For $proxy_add_x_forwarded_for`、`X-Real-IP`；`client_max_body_size 16k`；
  `proxy_read_timeout 10s`。
- `location = /healthz` 同样反代（便于外部探活）；其余 404；不暴露目录/metrics。
- 生产 worker 只绑 `127.0.0.1:15450`（不直接公网）。

### 7.2 `webrtc.fde2e.com.conf` 升级

- `location = /v1/ice` → 反代 worker；`proxy_intercept_errors on`，
  `error_page 502 503 504 = @ice_stun_only`，`@ice_stun_only` 返回一期静态 JSON
  （带 CORS/`max-age=300`）——worker 故障时 ICE 配置仍可用（仅 STUN）。
- 追加 `location = /v1/turn-credentials` → 同一 worker（证书未就绪时的兼容入口；
  鉴权仍由服务令牌保证）。
- `location = /healthz` 保持一期静态 `ok`；其余 404。

### 7.3 端口与登记

**待 PORT.md 段外例外表登记（本 change 不直接改主仓 PORT.md）**：

```md
| 3479 | TCP+UDP | webrtc-turn | fde2e-cloud（SWAS 防火墙层放行） | 公共 TURN 监听（webrtc.fde2e.com；REST 临时凭证） | 待登记 | 2026-11-09 |
| 49310-49350 | UDP | webrtc-turn | fde2e-cloud（同上） | 公共 TURN relay 端口段（与 49210-49250 隔离） | 待登记 | 2026-11-09 |
```

- worker HTTP 域名（`webrtc.worker.fde2e.com`）按项目纪律**免登记**（HTTP 域名）。
- worker 本机监听 `127.0.0.1:15450`（回环内部口，非公网）。
- 本地验证/开发口：worker 15450，coturn 宿主映射 34790→3479，relay 49310-49350。

## 8. omni 集成契约（只读参考 + 精确 diff 建议）

> 本 change **不改** omni 仓；以下为 omni 后续 change 的契约与建议 diff。原则：
> `SERVICE_SECRET` 只留在 omni 服务端环境；浏览器永远不接触服务密钥；凭证按 profile
> 缓存到 TTL 的 80%。

### 8.1 契约

- 调用：`POST https://webrtc.worker.fde2e.com/v1/turn-credentials`，签名头见 §2。
- 身份映射：`account` ＝ omni 部署绑定的 Hive 账号 id（无绑定时的稳定部署 id）；
  `sub` ＝ `omni-<profileId>`（把 profileId 归一为 `[A-Za-z0-9._-]` 子集并将总长截到 ≤64）。
- 响应 `iceServers` 直接用于 viewer 与 executor 的 `RTCConfiguration.iceServers`。
- 失败：`401/403/429` → 该 profile 降级 STUN-only 并在 UI 提示「官方 TURN 暂不可用」；
  `5xx`/网络错误 → 缓存旧凭证至过期，过期后降级 STUN-only；**不得**回退本地 `TURN_SECRET`
  （避免与「自建 TURN」模式混淆）。
- 缓存键：`account|sub|ttl`；到期前 20% 刷新；并发请求合并（单飞）。

### 8.2 建议 diff（omni 仓路径）

1. `apps/server/src/webrtc.ts`
   - 新增 env：`TURN_MODE`（`fde2e | custom | none`，默认 `none` 保持存量）、
     `TURN_API_URL`（默认 `https://webrtc.worker.fde2e.com`）、
     `TURN_API_SERVICE`（默认 `omni`）、`SERVICE_SECRET`（与 hive 同值）。
   - 抽出 `TurnCredentialProvider` 接口：
     - `custom`：保留现有 `mintTurnCredential`（本地 `TURN_SECRET`）。
     - `fde2e`：调用 worker（签名 + 单飞缓存），不再读取 `TURN_SECRET`。
     - `none`：仅 STUN。
   - `/api/webrtc/:profileId/config` 与 offer 的 executor `iceServers` 统一经 provider 取。
2. `apps/web/src/components/setup/SetupSteps.tsx`（`WebrtcFields`）
   - 增加官方 shadcn `RadioGroup`/`Select`（registry 一手件）选择「TURN 模式」：
     - `FDE2E 官方 TURN（自动凭证）`（推荐，新装默认）；
     - `自建 TURN（URL + 共享密钥）`；
     - `仅 STUN`。
   - `fde2e` 模式隐藏 `turnSecret` 输入，显示只读 URL `turn:webrtc.fde2e.com:3479` 与
     「凭证由 Hive 账号自动签发」说明。
3. `apps/web/src/components/setup/SetupPage.tsx`
   - `EMPTY_FORM.webrtc` 增加 `turnMode: 'fde2e'`；校验：
     `custom` 才要求 `turnUrl` 且非空、`turnSecret` 非空；`fde2e` 不校验 secret。
4. `apps/server/src/index.ts`
   - `SETUP_BASE_CONFIG.webrtc` 增加 `turnMode: 'fde2e'`；
   - setup `normalize`/`validate` 增加 `turnMode`；**存量迁移**：缺失字段时
     `turnUrl && turnSecret ? 'custom' : 'none'`（禁止把存量静默切到 fde2e）；
   - 写 env：`TURN_MODE`、`TURN_API_URL`；`fde2e` 模式**不写** `TURN_SECRET`。
5. `apps/web/src/api/setup.ts`：`SetupWebrtcInput` / `SetupConfigEcho` 增加 `turnMode`。
6. `apps/web/src/components/setup/SetupReview.tsx`：显示模式标签与生效 URL。
7. 测试：`apps/server/scripts/test-setup.mjs`、`test-setup-preserve.mjs` 增加
   `fde2e` 默认、`custom` 迁移、secret 不落盘断言。

## 9. hive 集成契约

- `account_id` ＝ hive `user.id`；子账号 `sub` ＝ 子账号 `user.id`（其 `parentAccountId`
  指向主账号）。worker 不读 hive 账户表，只信服务令牌调用方传入的标识。
- 未来 hive API 增加 `GET /api/webrtc/credentials`（登录会话）→ 服务端以
  `account=user.id` 调 worker → 返回 `iceServers`；浏览器不接触 `SERVICE_SECRET`。
  该路由属于后续 change（不在本期，避免把公共媒体凭证面与业务会话面耦合进首个落点）。
- 迁移 0004 与 hive 现有迁移同链（`pnpm db:migrate` 一次应用 0001→0004；0003 为 S2
  租户域名迁移，互不依赖）；
  worker 自带 `pnpm --filter @fde2e-hive/webrtc-worker db:migrate` 供独立部署。

## 10. 观测与审计

- 审计事件（`webrtc_events`）：
  - `turn.credential.issue`：`meta={sub, expiresAt, ttlSeconds, via}` + `account_id` + `service`；
  - `turn.credential.denied`：`meta={reason}`；
  - `turn.quota.update` / `turn.account.ban` / `turn.account.unban`：操作前后值/原因。
- **绝不记录** password / credential / `SERVICE_SECRET` / `TURN_SECRET` / 完整签名。
- 用量 API 聚合：签发数、拒绝数、活跃凭证、按天序列、最近事件（默认 50 条）；
  可按 account 过滤。
- 服务端请求日志：方法、路径（不含 query）、状态、耗时、service（有则）；**不含** body /
  账号查询参数 / 签名 / 密钥。

## 11. 安全边界与滥用防护

- TURN 数据面自有 `--total-quota` / `--user-quota` 上限，控制面配额双保险。
- 凭证 TTL 默认 1h，最长 24h；`--stale-nonce=600`。
- 封禁只阻止新签发；已签发凭证在 TTL 内仍可用（文档明确，不宣称即时吊销）。
- 签名失败不落库（防刷表）；服务令牌无固定 Bearer，抗重放。
- 多实例部署时 nonce 缓存需共享存储（本期单实例；运维注意标注）。
- worker 只绑回环，公网仅经 OpenResty；`TRUST_PROXY=true` 仅在生产边缘设置。

## 12. 测试与验收

- 单元：凭证数学（对照独立 HMAC + 冻结向量）、服务令牌规范（测试向量、窗、重放、
  body/path 篡改）。
- 集成（真 PG，独立库 `hive_test_webrtc`）：签发/审计/配额/过期/封禁/ICE/管理 API/
  healthz 探针注入。
- E2E（本地真 coturn）：`E2E_TURN_*` 环境变量启用——
  ① 签名调用 `POST /v1/turn-credentials`；② 用返回 username/credential 对
  `127.0.0.1:34790` 做 TURN Allocate；③ 断言 XOR-RELAYED-ADDRESS 端口 ∈ 49310-49350；
  ④ `Refresh(LIFETIME=0)` 释放。
- 探针：`turn-healthcheck` 的 `STUN_ONLY=1`（PASS）与 TURN 模式（PASS）分别对本地栈执行。
- 绿门：`pnpm typecheck` 0 错；`pnpm test` 全绿（原 78 项不回归 + worker 测试）；
  worker 集成测试绿；本地 coturn 栈 Allocate/探针证据入报告。

## 13. 待办（主线程/部署线）

1. PORT.md 登记 `3479/TCP+UDP`、`49310-49350/UDP`（本 change 仅列出待登记清单）。
2. 签发 `webrtc.worker.fde2e.com` 证书（或改单级域名 `webrtc-worker.fde2e.com` 复用泛证书）。
3. SWAS 防火墙放行 3479/49310-49350；DNS `webrtc.worker` A 记录。
4. 生成生产 `SERVICE_SECRET` / `TURN_SECRET`（≥32 字符），只存服务器 env（600）。
5. omni 后续 change 按 §8 diff 合并；hive API 自助路由另立。
