# Design: hive-endpoint-unify（v0.1，待调查结论回填）

## 0. 决策门

两份调查必须先落地，本文档只记录已定方向；标 `【待调查】` 的条目在报告回来后一次定稿：

- `.agents/reports/hive/endpoint-research/REPORT.md`（协议选型/带宽/吊销/自定义域名）
- `.agents/reports/hive/app-integration-research/REPORT.md`（多 origin 部署约束）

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

账号额度：`accounts.bandwidth_limit_kbps` 默认 `20480`（20 Mbps），可由管理员调整；
校验 = Σ(active endpoints.bandwidth_kbps) + Σ(active TURN 分配额度) ≤ 账号额度。

## 2. 代理模式（proxy）

- 上游 URL 允许 path；请求 `/<fqdn-path>` 的拼接规则与穿越防护：**先规范化再用 `url.JoinPath`**，
  `..`/编码穿越一律 400。
- 自定义 HEADERS：只允许非敏感头白名单；值做 CR/LF 清洗；禁止覆盖 `Host/Authorization/Cookie/
  X-Forwarded-*`。
- 流式/WebSocket/SSE：stdlib ReverseProxy 已支持；保留 `Upgrade`/`Flusher` 路径（现有 site 已有）。
- 缓存：路由 1s；revoke 通过 `Invalidate` 立即生效。

## 3. 隧道模式（tunnel）

【待调查】v1 协议集合与客户端形态：

- 若保留 frp：server plugin 在 `NewProxy.change` 下发 `transport.bandwidthLimit`（单位待证），
  协议 http/tcp/udp 由 frpc 决定；客户端继续用 frpc 配置（一次性下发）。
- 若增加 QUIC/自有协议：新增 Go 客户端子命令（`hive-worker client` 或独立 `hive tunnel`），
  quic-go 多路复用 + token 认证；v1 不作为默认，先做实验分支。

## 4. 过期/吊销

- 默认 `expires_at = NULL`（永不过期）；用户可设任意未来时间。
- 吊销：写 `status=revoked` + 清 site 路由缓存 + frps 凭据校验查库（每次 Login 校验，非缓存）；
  TURN 凭证吊销：pion 认证回调按 username 内的 accountId 查账号状态 + 吊销集合。
- 过期：由数据面按行判断（`expires_at > now()`），不依赖后台任务。

## 5. TURN / ICE

- 凭证默认长有效期（实现：username 内 expiry 为 far-future，具体值待调查），用户可改短/改长；
  带宽额度随凭证签发进行分配校验。
- `/api/webrtc/ice` 返回 `{ iceServers: [stun..., turn...], ttl, expiresAt, quota: {bandwidthKbps...} }`。
- 可复制配置 = `iceServers` 全量（含 STUN）+ 用户名/凭据 + 过期策略说明。

## 6. 迁移

- 破坏性：新迁移 `0004_endpoints.sql`（编号以当前 main 顺延为准），删 `domains`/`tunnels` 旧表。
- API：删除 `/api/domains*`、`/api/tunnels*`，新增 `/api/endpoints*`；Web/CLI 同批切换。
- 参考实现：沿用 `resources_*.go` 的配额锁/审计/scope 模式；不保留兼容层。

## 7. 风险

| 风险 | 缓解 |
|---|---|
| 带宽限额在数据面无法精确执行 | 调查给出 frp/TURN 的 hook 证据；无法精确则 v1 只做「额度校验 + 连接级限速」并登记 |
| 自有域名证书自动化工作量大 | v1 只做 label；v2 独立 change 做 ACME |
| 破坏性 API 改动影响 CLI/前端 | 同一发布窗口；OpenAPI 重新生成；E2E 覆盖 |
| 长有效期凭证被盗用 | 可吊销 + 账号封禁实时校验 + 带宽上限；审计记录每次签发 |
