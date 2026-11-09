# Design: tunnel-worker-service

## 0. 结论与边界

一条纵线：**hive 账号 → tunnel.worker 通道（令牌/配额/审计）→ site.worker channel 路由
（Host 透传）→ 生产 frps vhost → 用户 frpc → 本地服务**。

- 规则单源：`packages/shared`（username/service slug/host 构造解析/服务签名/通道目标校验）。
- 状态单源：tunnel.worker 的 `tunnel_channels`（通道生命周期）；hive 的 `auth_events`
  记录用户面动作；site.worker 的 `site_routes` 仍是**派生态**（由 tunnel.worker 同步驱动）。
- 安全单源：**每通道令牌只存哈希**；frps 不设全局 token（TLS 承担传输加密），认证由
  frps server plugin 校验每通道令牌完成；密钥/令牌只存在生产环境与进程内存。
- 价格永不入 schema：本 change 所有表/事件不含金额、套餐、计费字段。
- 生产 frps 与既有 dev frps（13600/13601）**完全隔离**：独立容器、独立端口、独立 token、
  独立 vhost 口；不复用 dev frps 的配置/文件/进程。

## 1. 通道模型与迁移

`apps/tunnel-worker/db/migrations/0001_tunnel_channels.sql`：

```sql
CREATE TABLE tunnel_channels (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id      text NOT NULL,                 -- hive "user".id
  username     text NOT NULL,                 -- 冗余：fqdn/subdomain 可复算，账号名不可改
  slug         text NOT NULL,                 -- shared 白名单 service slug
  subdomain    text NOT NULL,                 -- <slug>-<username>（frps subdomain）
  proxy_name   text NOT NULL,                 -- frpc/NewProxy 唯一名（tunnel-<id>）
  fqdn         text NOT NULL,                 -- <slug>-<username>.site.fde2e.com
  token_hash   text NOT NULL,                 -- sha256(通道令牌) hex；明文永不入库
  target_host  text NOT NULL,                 -- 用户本地服务 host（默认 127.0.0.1）
  target_port  integer NOT NULL CHECK (target_port BETWEEN 1 AND 65535),
  status       text NOT NULL DEFAULT 'active'
               CHECK (status IN ('active','revoked','expired')),
  expires_at   timestamptz NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  revoked_at   timestamptz,
  revoked_by   text,
  CHECK (status <> 'revoked' OR revoked_at IS NOT NULL)
);

CREATE UNIQUE INDEX tunnel_channels_active_fqdn_uq
  ON tunnel_channels (fqdn) WHERE status = 'active';
CREATE UNIQUE INDEX tunnel_channels_active_user_slug_uq
  ON tunnel_channels (user_id, slug) WHERE status = 'active';
CREATE INDEX tunnel_channels_user_idx ON tunnel_channels (user_id, created_at DESC);
CREATE INDEX tunnel_channels_expiry_idx
  ON tunnel_channels (expires_at) WHERE status = 'active';

CREATE TABLE tunnel_events (                  -- append-only；无价格字段
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  channel_id uuid,
  user_id    text,
  type       text NOT NULL,                   -- tunnel.channel.create/revoke/expire/reject | tunnel.plugin.reject
  meta       jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX tunnel_events_channel_idx ON tunnel_events (channel_id, created_at DESC);
CREATE INDEX tunnel_events_type_idx ON tunnel_events (type, created_at DESC);
```

迁移 runner 使用独立记录表 `tunnel_schema_migrations`（与 hive `schema_migrations`、
site.worker `site_schema_migrations` 同库共存不冲突）。

## 2. 令牌与安全模型

### 2.1 每通道令牌

- 创建时 `randomBytes(32).toString('base64url')`（43 字符）；明文**只在创建响应返回一次**，
  库内写 `sha256(token)` hex；列表/详情永不回显明文。
- 校验用常量时间比较（`timingSafeEqual`）。
- 令牌用途：frpc `metadatas.channelId/channelToken`（配置模板/创建响应展示）。
- 不落日志：`tunnel_events.meta`、结构化请求日志、错误信息都不含 token；只允许 `channelId`。

### 2.2 frps 单实例认证与 server plugin

frps v0.62.1 只有一个全局 `auth.token`，且该 token **同时是控制连接加密密钥**
（`ServerAuth.EncryptionKey() = []byte(token)`）——per-channel 令牌无法与单实例全局 token
同时匹配，否则登录后控制流会因密钥不一致而 EOF。因此生产设计：

1. **frps 不设全局 `auth.token`**（空）；控制连接加密由 `transport.tls.force=true` 的 TLS
   承担，客户端模板 `transport.tls.enable=true`。
2. 用户 frpc 的通道令牌只放在 `metadatas.channelId/channelToken`（不写 `auth.token`）。
3. frps 在 Login/NewProxy 调用 server plugin（`[[httpPlugins]]`，`ops=["Login","NewProxy"]`）：
   - plugin 从 `content.metas` / `content.user.metas` 取 channelId/channelToken，查库校验
     status='active'、未过期、`sha256` 哈希一致；
   - Login：合法即放行（frps 用空 token 校验 privilege_key，前后一致）；
   - NewProxy：校验 `proxy_name == tunnel-<id>`、`proxy_type == "http"`、
     `subdomain == <slug>-<username>`，不符拒绝；`custom_domains` 出现即拒绝。
4. plugin 路径含 `FRPS_PLUGIN_SECRET`（`/frps/plugin/<secret>`），只有 frps 配置知道；
   plugin 端点默认只监听回环（生产 frps `network_mode: host`）。
5. **失败关闭**：plugin 不可达/拒绝 → frps 登录/建 proxy 失败；通道 revoked/expired →
   新登录/新 proxy 全部拒绝；已建立连接的下游访问由 site.worker 路由吊销负责（§4.3）。
6. 安全等价：无全局 token 不等于无认证——没有有效通道令牌的 frpc 在 plugin Login 即被拒；
   TLS 保护传输；通道令牌 256 位随机且只存哈希。

`subdomainHost=site.fde2e.com` + frpc `subdomain=<slug>-<username>`（**不用
`customDomains`**：frp 明确要求 subdomainHost 非空时 customDomains 不得是其子域）。
frps vhost 口仅回环（生产 `proxyBindAddr=127.0.0.1`），公网只暴露控制口 13790。

## 3. tunnel.worker 控制面

### 3.1 配置（环境变量，非 schema）

| 变量 | 默认 | 说明 |
|---|---|---|
| `DATABASE_URL` | 必填 | tunnel 自有库（可与 hive/site 同实例不同库） |
| `PORT` / `HOST` | `15470` / `127.0.0.1` | 回环；E2E 需 `HOST=0.0.0.0` 供容器 plugin 回调 |
| `TUNNEL_SERVICE_SECRET` | 无 | hive → tunnel.worker HMAC 密钥（≥32；缺失则 503） |
| `SITE_WORKER_BASE_URL` | `http://127.0.0.1:15440` | site.worker 内网地址 |
| `SITE_WORKER_SERVICE_SECRET` | 无 | tunnel.worker → site.worker HMAC 密钥（与 site.worker `SERVICE_SECRET` 一致） |
| `FRPS_VHOST_URL` | `http://127.0.0.1:18080` | channel 路由 target（frps vhost 回环口） |
| `FRPS_PLUGIN_SECRET` | 无 | plugin 路径秘密段；建议随机 32+ |
| `TUNNEL_MAX_ACTIVE_CHANNELS` | 5 | 每账号 active 通道上限（1–100） |
| `TUNNEL_DAILY_CREATE_LIMIT` | 10 | 每账号 24h 创建上限（1–100） |
| `TUNNEL_DEFAULT_EXPIRES_DAYS` | 30 | 默认有效期（1–365） |
| `TUNNEL_REAP_INTERVAL_MS` | 60000 | 过期回收扫描间隔 |

### 3.2 服务令牌 API（hive 调用；HMAC 签名同 shared `service-auth`）

- `POST /api/channels`
  ```json
  { "userId": "...", "username": "zhangsan", "slug": "app",
    "targetHost": "127.0.0.1", "targetPort": 8788,
    "actorId": "...", "expiresInDays": 30 }
  ```
  流程：校验 slug/username/host/port → 预检配额 → 构造 `subdomain/fqdn/proxyName` →
  `siteWorker.upsertRoute({host: fqdn, targetKind:'channel', target: FRPS_VHOST_URL,
  domainId:<channelId>})` → 事务内 `pg_advisory_xact_lock(hashtext(userId))` 重查配额并插入
  channel 行 + `tunnel.channel.create` 事件 → 返回
  `{channel, token, frpc:{proxyName,subdomain,subdomainHost,targetHost,targetPort}}`。
  任一步失败：撤销已建 route/已插行（fail-closed 补偿），不返回 token。
- `GET /api/channels?userId=&all=true&status=active|revoked|expired`
  先 `reapExpired`（该 scope），再返回 `{total, items}`；`all=true` 供 admin 对账。
- `DELETE /api/channels/:id` body `{actorId?, reason?}`：幂等（已 revoked/expired 也 200）；
  先 `siteWorker.revokeRoute(fqdn)`，再事务更新 status+`tunnel.channel.revoke` 事件；
  DB 失败则尽力重建 route。
- `GET /healthz`：DB `SELECT 1` 成功 → `{ok:true}`；否则 503。

### 3.3 配额、过期与审计

- 配额双重检查：创建前快速预检 + 事务内 `pg_advisory_xact_lock(hashtext(user_id))`
  后重算（active 数、近 24h 创建数），严格不超限。
  - active 超限 → 409 `E_TUNNEL_QUOTA` `{quota:"active",limit,used}`；
  - 日创建超限 → 409 `E_TUNNEL_QUOTA` `{quota:"daily",limit,used}`。
- 过期：`expires_at <= now()` 的 active 行由 reaper（启动 + 每 60s + list 前）处理：
  **先**吊销 site.worker route，**再**置 `expired` + `tunnel.channel.expire` 审计；
  route 吊销失败则保留 active 等下一轮（不制造「已过期但仍转发」）。
- 审计：`tunnel_events` append-only，写失败 fail-closed（create 回滚；revoke 返回 5xx
  可重试）；plugin 拒绝 best-effort 记 `tunnel.plugin.reject`（不阻断 frps 的拒绝响应）。

### 3.4 与 site.worker/hive 的对账

- create：site.worker route 先于 channel 行；行失败则 revoke route。
- revoke：site.worker route 先吊销；DB 失败则 upsert 恢复。
- 人工对账：`GET /api/channels?all=true`（tunnel）vs `GET /api/routes?status=active`
  （site.worker）；按 fqdn/proxy 对照。部署 README 给命令，不做后台 daemon 双写对账。

## 4. site.worker 通道转发

### 4.1 Host 保真

upstream 路由维持现状（Host 改写为目标 host）。**channel 路由**必须让 frps 看到原始站点
Host（vhost 按 Host 选 proxy）：

- target = `FRPS_VHOST_URL`（如 `http://127.0.0.1:18080`），仅决定 TCP 连接；
- 请求头 `Host = <slug>-<username>.site.fde2e.com`（规范化、无端口）；
- `X-Forwarded-Host` 仍为原始 Host，`X-Forwarded-For` 追加客户端 IP；
- 由于 Node 内置 `fetch` 会强制覆盖 Host（实测），channel 分支用 `node:http/https`
  流式转发：原 method/path/query/body、过滤 hop-by-hop、30s 超时、客户端 abort 透传；
  上游不可达 502、超时 504（品牌页）；响应加 `x-site-route-version`。
- 不代理 Upgrade（保持既有 501/不支持语义）；HTTPS target 走 `node:https`。

### 4.2 路由注册

tunnel.worker 用服务令牌调 site.worker `POST /api/routes`：
`{host, targetKind:"channel", target:"<FRPS_VHOST_URL>", domainId:<channelId>}`
（用通道 id 作 domainId：site.worker 的冲突检测/对账以非空 domainId 为边界，避免覆盖
其他来源的 active 路由）。
site.worker 既有 host 解析/冲突/幂等/缓存语义全部复用；channel 与 upstream 冲突时
返回 `E_ROUTE_CONFLICT`，tunnel.worker 回滚通道创建。

### 4.3 吊销/过期语义

- 吊销通道 → site.worker 路由 revoked（本实例立即失效，多实例 ≤1s TTL）→ 公网 404；
  即使用户 frpc 仍连着，vhost 也不可达。frps plugin 同时拒绝该通道的新登录/新 proxy。
- 过期 → reaper 同样先吊销路由；plugin 到期即拒。
- 用户侧 UI 明确提示：吊销后请停止本机 frpc（令牌失效）。

## 5. 生产 frps 数据面（`deploy/tunnel/`）

### 5.1 端口与隔离

| 端口 | 位置 | 用途 | 登记 |
|---|---|---|---|
| 13790/TCP | 公网 | frps 控制口（frpc 登录） | **待 PORT.md 登记 + 防火墙放行（S6）** |
| 18080/TCP | 127.0.0.1 | frps vhost HTTP（site.worker 回环访问） | 仅回环，不登记 |
| 17001/TCP | 127.0.0.1 | frps dashboard/healthz（运维） | 仅回环，不登记 |
| 15470/TCP | 127.0.0.1 | tunnel.worker + frps plugin | 仅回环，不登记 |

与 dev frps 13600/13601 无共享：独立 compose 项目 `fde2e-tunnel`、独立容器
`fde2e-tunnel-frps`、独立 token、独立 vhost 口。生产 frps 用 `network_mode: host`
（Linux）以便 `proxyBindAddr=127.0.0.1` 与 plugin 回环；若必须 bridge，则 vhost 口只能
publish 到回环并接受容器内 `proxyBindAddr=0.0.0.0`（README 给两套说明）。

### 5.2 frps 配置

```toml
bindAddr = "0.0.0.0"
bindPort = {{ .Envs.FRPS_BIND_PORT }}            # 13790
proxyBindAddr = "{{ .Envs.FRPS_PROXY_BIND_ADDR }}" # 生产 127.0.0.1
vhostHTTPPort = {{ .Envs.FRPS_VHOST_HTTP_PORT }}   # 18080
subdomainHost = "{{ .Envs.FRPS_SUBDOMAIN_HOST }}"  # site.fde2e.com
transport.tls.force = true
auth.method = "token"                            # 不设 auth.token（见 §2.2）
webServer.addr = "{{ .Envs.FRPS_ADMIN_ADDR }}"     # 127.0.0.1
webServer.port = {{ .Envs.FRPS_ADMIN_PORT }}       # 17001
[[httpPlugins]]
name = "tunnel-channel-auth"
addr = "{{ .Envs.FRPS_PLUGIN_ADDR }}"              # 127.0.0.1:15470
path = "{{ .Envs.FRPS_PLUGIN_PATH }}"              # /frps/plugin/<secret>
ops = ["Login", "NewProxy"]
```

frp 原生支持 `{{ .Envs.X }}` 模板；token/路径不入库、不入日志。

### 5.3 网关链路

```
https://<slug>-<username>.site.fde2e.com
  → OpenResty 443（*.site.fde2e.com 证书，S6）
  → site.worker（Host 路由，target_kind='channel'）
  → http://127.0.0.1:18080（frps vhost，Host 透传）
  → frps 按 subdomain 找 proxy
  → 用户 frpc（TLS + 通道令牌 + plugin 校验）
  → <targetHost>:<targetPort>（用户本地服务）
```

### 5.4 frpc 模板与 omni 对接

`frpc.template.toml`（占位符，直接粘贴进 omni frpc 卡/生成器）：

```toml
serverAddr = "<FRPS_SERVER_ADDR>"
serverPort = <FRPS_SERVER_PORT>
transport.tls.enable = true
metadatas.channelId = "<CHANNEL_ID>"
metadatas.channelToken = "<CHANNEL_TOKEN>"

[[proxies]]
name = "tunnel-<CHANNEL_ID>"
type = "http"
localIP = "<TARGET_HOST>"
localPort = <TARGET_PORT>
subdomain = "<SLUG>-<USERNAME>"
```

> 不设置 frpc `user`：frp 会在服务端把 proxy 名变成 `user.<name>`，与 plugin 校验的
> `tunnel-<id>` 不一致；通道身份由 `metadatas.channelId` 表达，不依赖 user 前缀。

## 6. hive 代理与 UI

### 6.1 API

- `GET /api/tunnels/options`：`{siteDomain, serviceSlugs, maxActiveChannels,
  dailyCreateLimit, expiresDays, frps:{serverAddr,serverPort,tls}, defaultTarget:{host,port},
  username}`——UI 选项单源。
- `POST /api/tunnels` body `{serviceSlug,targetHost,targetPort,expiresInDays?}`：
  owner=当前账号；调 tunnel.worker create（带 userId/username/actorId）→ 返回
  `{channel, token, frpcToml, frpc}`；proxy 层限流（10/h/IP）；
  写 `tunnel.channel.create` 审计，失败则调 tunnel.worker revoke 补偿（500）。
- `GET /api/tunnels?page=&pageSize=&status=&all=true&userId=`：普通账号只看自己；
  admin `all=true` 全库；`userId` 仅 admin。分页由 hive 内存切片（tunnel 返回全量）或
  tunnel 支持 limit/offset；本期 tunnel 全量 + hive 切片（通道数有配额上限）。
- `DELETE /api/tunnels/:id`：owner/admin；调 tunnel.worker revoke → 写
  `tunnel.channel.revoke` 审计；审计失败 500（可重试，revoke 幂等）。
- 错误映射：`E_TUNNEL_QUOTA`/`E_TUNNEL_CONFLICT`/`E_VALIDATION` 原样透出；
  tunnel.worker 不可达/未配置 → 503 `E_UNAVAILABLE`。

### 6.2 配置（hive）

| 变量 | 默认 | 说明 |
|---|---|---|
| `TUNNEL_SERVICE_SECRET` | 无 | 与 tunnel.worker 一致；缺失则隧道 API 503 |
| `TUNNEL_WORKER_BASE_URL` | `http://127.0.0.1:15470` | tunnel.worker 地址 |
| `TUNNEL_WORKER_TIMEOUT_MS` | 5000 | 服务调用超时 |
| `TUNNEL_FRPS_SERVER_ADDR` | 无 | 给用户 frpc 的 serverAddr（公网） |
| `TUNNEL_FRPS_SERVER_PORT` | 13790 | 给用户 frpc 的 serverPort |
| `TUNNEL_FRPS_TLS` | true | 给用户 frpc 的 TLS 开关 |
| `TUNNEL_DEFAULT_TARGET_HOST` | 127.0.0.1 | 创建表单默认 localIP |
| `TUNNEL_DEFAULT_TARGET_PORT` | 8788 | 创建表单默认 localPort（omni userPort） |
| `TUNNEL_DEFAULT_EXPIRES_DAYS` | 30 | 默认有效期 |

### 6.3 UI

- 路由 `/tunnels`（登录即可；admin 自动 `all=true` 看全库）；`/admin/tunnels` 复用同页
  或侧栏直接链 `/tunnels`（本期侧栏一项 + 账户中心按钮）。
- 页面状态：加载骨架 / 空态 / 列表（active/revoked/expired + 过期时间 + 目标）/
  创建对话框（服务 slug 选择 + 域名实时预览 + localIP/localPort + 配额提示）/
  创建成功配置对话框（frpc TOML、复制、令牌只显示一次警告）/ 吊销确认（说明路由立即 404、
  请停止本机 frpc）/ 错误 + 重试。
- 390 表格横向滚动 + sticky 操作列；亮暗自适应；只组合既有 shadcn 官方底座件。
- 截图：`tools/screenshot-tunnel-worker.mjs` 对 `vite preview`（构建产物）注入 mock API，
  全状态 × 390/1280 × 亮/暗，落 `.agents/reports/hive/tunnel-worker/shots/`（manifest.json）。

## 7. omni「官方通道」集成契约（本期只给 diff 建议）

目标：omni 设置向导的 frpc 卡增加「从 Hive 领取官方通道」——一次点击拿到
`serverAddr/serverPort/tls/customDomain/channelId/channelToken` 并回填。

精确建议（不修改 omni 仓）：

1. `scripts/lib/frpc.mjs`
   - `proxyOf(frpc)`：新增 `subdomain` 分支——`frpc.subdomain` 非空 →
     `{type:'http', subdomain}`（优先级高于 customDomain）。
   - `renderFrpcToml(cfg)`：在代理块写 `subdomain = "<...>"`；全局写
     `metadatas.channelId = "<...>"`、`metadatas.channelToken = "<...>"`；
     不写 `auth.token`（frps 不设全局 token，认证在 metadata）。
   - `frpcClientErrors`：`subdomain` 非空时要求 `channelId/channelToken` 非空，且
     不再要求 `authToken`（官方通道不写 auth.token）。
2. `apps/web/src/components/setup/SetupSteps.tsx`
   - `FrpcFormValue` 增 `channelId: string; channelToken: string; subdomain: string`；
     官方通道回填：`serverAddr=TUNNEL_FRPS_SERVER_ADDR`、`serverPort`、
     `tls=true`、`customDomain=channel.fqdn`、
     `subdomain=<slug>-<username>`、`channelId=channel.id`、`channelToken=token`。
   - 卡片加「从 Hive 领取官方通道」按钮：`POST {HIVE_ORIGIN}/api/tunnels`（session cookie，
     `credentials:'include'`；hive `WEB_ORIGINS` 需加入 omni 本地 origin），成功后
     patch 表单并提示「保存后重启 frpc 生效」。
   - 服务端 `/api/setup/apply` 的 schema 接受新字段并落 config.json（CLI 独占不变）。
3. 兼容：未配置 `subdomain/channelId` 时行为与现状完全一致（customDomain/remotePort 老路径）。

## 8. 端到端本地实证

`deploy/tunnel/e2e/run-e2e.mjs`（Node 脚本，自起/自收）：

1. 复用 `hive-dev-db`；建 `hive_e2e_tunnel`；跑 api/site/tunnel 三套迁移。
2. 起 api(15433)/site.worker(15440)/tunnel.worker(15470, E2E 期间 `HOST=0.0.0.0`)。
3. 注册用户 → `POST /api/tunnels` 创建通道（`targetHost=echo,targetPort=8080`）。
4. 生成 `frps.toml`/`frpc.toml`，`docker compose -f deploy/tunnel/e2e/docker-compose.yml up -d`
   （frps 控制 17000、vhost 18080 回环、admin 17001 回环；frpc 连 frps；echo 服务）。
5. 轮询 `curl -H 'Host: app-<user>.site.fde2e.com' http://127.0.0.1:15440/hello`
   → 200 且 body 来自 echo（证明 site.worker → frps → frpc → echo 全链路）。
6. `DELETE /api/tunnels/:id` → 再 curl → 404。
7. 配额：E2E 设 `TUNNEL_MAX_ACTIVE_CHANNELS=2`，第 3 个创建 409 `E_TUNNEL_QUOTA`；
   审计断言：`auth_events` 的 `tunnel.channel.create/revoke` 行、`tunnel_events` 的
   create/revoke/plugin 行。
8. 清理：`docker compose down -v`、杀子进程、drop `hive_e2e_tunnel`；保留 `hive-dev-db`。

## 9. 决策记录

1. frps 单实例不做「每通道 frps」，而用 **server plugin 认证每通道令牌**：frp 的
   `auth.token` 同时是控制连接加密密钥，因此 frps 不设全局 token，TLS 承担传输加密；
   用户只持通道令牌，无有效令牌的 frpc 在 Login 即被拒。
2. 用 `subdomain` 而非 `customDomains`：frp 明确 subdomainHost 非空时 customDomains 不得
   是其子域。
3. channel 转发用 node:http(s) 保真 Host：Node fetch 会覆盖 Host（实测），vhost 语义必须
   原样 Host。
4. 令牌只存哈希、只回显一次；列表永不回显；轮换=吊销重建（本期不做 rotate API）。
5. 过期/吊销先动网关路由再动 DB，失败保留 active 等重试（不制造「DB 已死、网关还活」）。
6. 配额在 tunnel.worker 用 advisory lock 严格化；hive 只做权限与限流，不重复计数。
7. UI 只组合既有 shadcn base-nova 官方底座件；截图走 mock API 的确定性矩阵。
8. 不新增第三方运行时依赖；site.worker 用 Node 内置 http/https。
