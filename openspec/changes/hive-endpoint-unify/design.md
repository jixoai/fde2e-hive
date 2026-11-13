# Design: hive-endpoint-unify（v1.0，调查已回填）

## 0. 决策门（已关闭）

- `.agents/reports/hive/endpoint-research/REPORT.md`（协议/带宽/吊销/自定义域名，2026-11-11）
- `.agents/reports/hive/app-integration-research/REPORT.md`（多 origin 部署约束）

**协议结论（v1）**：proxy 模式 + 现有 frp HTTP(含 WebSocket) 通道 + 可选 frp QUIC transport；
TCP 进 v1（frp 已支持），UDP 放 v1.1（端口段/防火墙/配额复杂度高）。
不引入 rathole/cloudflared/WireGuard/自研 QUIC/SSH：分别因运维成本、依赖 Cloudflare 控制面、
非反向隧道语义、客户端与协议全自研、无每接入点 token。

## 1. 资源模型

```text
endpoints
  id, account_id
  label            -- 用户自定义子域 label（<label>.site.fde2e.com）
  fqdn             -- 派生或自有域名（v2）
  mode             -- proxy | tunnel
  protocol         -- http | https | tcp | udp | quic  【v1 集合待调查】
  upstream_url     -- proxy 模式：公网 URL（可含 path）
  upstream_path_mode -- prefix | strip | exact      【待调查默认】
  request_headers  -- jsonb，白名单注入（禁 Host/Authorization/Cookie/Forwarded）
  target_host, target_port -- tunnel 模式
  credentials      -- 客户端凭据（哈希存储；明文一次性）
  bandwidth_kbps   -- 本接入点分配的带宽（账号额度内）
  expires_at       -- NULL = 永不过期
  status           -- active | revoked | expired
  created_at, revoked_at, last_seen_at
```

账号额度：`accounts.bandwidth_kbps` 默认 `20000`（20 Mbps）、`turn_bandwidth_kbps` 默认 `2000`；
校验 = Σ(active endpoints.bandwidth_kbps) + accounts.turn_bandwidth_kbps ≤ 账号额度，在
`pg_advisory_xact_lock(hashtext(account_id))` 下完成；超额 409 `E_BANDWIDTH_EXHAUSTED`。
单位一律 kbps（显示 Mbps），frp 下发时换算为 **bytes/second**（20Mbps = 2,500,000 B/s）。

## 2. 代理模式（proxy）

- 上游 URL 允许 path；请求 `/<fqdn-path>` 的拼接规则与穿越防护：**先规范化再用 `url.JoinPath`**，
  `..`/编码穿越一律 400。
- 自定义 HEADERS：只允许非敏感头；值做 CR/LF 清洗并**加密存储**（可承载 secret）；禁止覆盖
  `Host/Authorization/Cookie/X-Forwarded-*`。
- SSRF（P0）：upstream 目标禁止 loopback/私网/链路本地/ULA/CGNAT/元数据；注册期 + dial-time 双重校验，
  直接拨解析后的 IP 防 DNS rebinding；`SITE_ALLOW_PRIVATE_UPSTREAMS` 仅本地测试可开。
- 路径（P0）：unescape 后逐段校验 `..`（含编码变体）；base 与请求路径都拒绝穿越。
- 流式/WebSocket/SSE：去掉总超时，用连接/响应头超时；OpenResty 侧需补 Upgrade/长超时配置（运维项）。
- 缓存：路由 1s；建议加 `LISTEN/NOTIFY` 做 <100ms 失效。

## 3. 隧道模式（tunnel）

v1 = frp（现有 plugin），协议：HTTP/HTTPS（含 WebSocket）+ TCP；frp 可切 QUIC transport 提性能。
UDP 与自定义域名放 v1.1。

- 带宽：plugin 在 `NewProxy.change` 下发 `transport.bandwidthLimit`（**bytes/second**，frp 只认 KB/MB
  后缀；同时强制 `bandwidth_limit_mode="server"`，否则 frpc 可切 client 模式绕过）。
  现有 `canonicalProxyContent` 未处理这两个字段且未删除 `host_header_rewrite/headers/http_user/http_pwd`，
  属安全缺口，必须一并修。
- 限制：frp limiter 在 proxy 注册时创建，改带宽需 frpc 重连生效；API 返回提示。
- TCP 端口：由 frps 动态端口段分配，需登记 PORT.md 并放行防火墙（v1 实施时定端口段）。
- 客户端仍是 frpc；一次性配置下发（含 QUIC 开关）。

## 4. 过期/吊销

- 默认 `expires_at = NULL`（永不过期）；用户可设任意未来时间。
- 吊销必须同时控制**路由与凭据**：endpoint 状态 → site 404（≤1s，`LISTEN/NOTIFY` 目标 <100ms）+
  frps Login 拒绝；当前 frp 吊销只改 DB、不断已连 frpc，需补充拒绝/断开策略。
- TURN：`turn_credentials` 表 + 自定义 AuthHandler 校验 revoked/账号状态；**每次 Allocate/Refresh/
  CreatePermission 都会调用**，必须 30–60s 正缓存 / 5–30s 负缓存；立即断开存量 allocation 需在
  `RelayAddressGenerator` 维护 `map[userID][]io.Closer` 并在吊销时关闭。
- 过期：数据面按行判断（`expires_at > now()`），不依赖后台任务。

## 5. TURN / ICE

- 默认不过期：username expiry 用 `4102444800`（2100-01-01）；但 allocation 本身仍受 RFC 5766
  1 小时上限约束（客户端 Refresh 续期），UI 不展示「1 小时过期」。
- 带宽：账号 `turn_bandwidth_kbps` 默认 2000，从 20Mbps 池中扣；pion 无内置限速，包装
  `RelayAddressGenerator` 的 PacketConn/Listener/Conn 做**每账号共享令牌桶**（UDP `AllowN` 丢包、
  TCP `WaitN` 背压）；`QuotaHandler` 只管并发 allocation。
- 容量：relay 端口现仅 49310–49350（41 个）→ v1 扩到 200 个并在防火墙/PORT.md 同步。
- `/api/webrtc/ice` 返回 STUN+TURN、`ttl`、`expiresAt`、`quota{bandwidthKbps, ...}`；
  可复制配置含 STUN。

## 6. 迁移

- 破坏性：新迁移 `0004_endpoints.sql` + `0005_endpoint_headers.sql`（编号以当前 main 顺延），
  删 `domains`/`tunnels`；加 `accounts.bandwidth_kbps`/`turn_bandwidth_kbps`。
- API（9 路径）：`GET/POST /api/endpoints`、`GET/PATCH /api/endpoints/{id}`、
  `POST /{id}/revoke|release|rotate-token`、`GET/PUT /api/endpoints/bandwidth`、`GET /options`。
- Web：两页合并为 `endpoints-page`，`/domains`、`/tunnels` 308 → `/endpoints?mode=proxy|tunnel`。
- 不保留旧 API 别名（破坏性，前端/CLI 同批）。
- 参考实现：沿用 `resources_*.go` 的配额锁/审计/scope 模式。

## 7. 风险

| 风险 | 缓解 |
|---|---|
| 带宽限额在数据面无法精确执行 | 调查给出 frp/TURN 的 hook 证据；无法精确则 v1 只做「额度校验 + 连接级限速」并登记 |
| 自有域名证书自动化工作量大 | v1 只做 label；v2 独立 change 做 ACME |
| 破坏性 API 改动影响 CLI/前端 | 同一发布窗口；OpenAPI 重新生成；E2E 覆盖 |
| 长有效期凭证被盗用 | 可吊销 + 账号封禁实时校验 + 带宽上限；审计记录每次签发 |
| **SSRF / 路径穿越（已确认现存）** | 本 change 实施前先修 site 网关（`fix/site-ssrf`）：私网/回环/元数据禁拨、dial-time IP 钉住、`..` 段拒绝 |
| 带宽超卖 | 账号级 sum 校验 + frp 每 proxy 限速 + TURN 账号共享桶；超额拒绝 |
| frp 带宽绕过 | 强制 `bandwidth_limit_mode=server`，删除可覆写路由字段 |
| TURN relay 端口耗尽 | 扩到 200 端口并同步防火墙 |
