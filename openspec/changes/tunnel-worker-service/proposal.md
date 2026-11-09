# Change: tunnel-worker-service

## Why

S2 `tenant-domains-and-site-worker` 已把「账号 → 域名 → site.worker 网关路由」打通，但
`target_kind='channel'` 仍只是同构的 HTTP 直连占位：用户没有一条**从公网域名安全回到本机
服务**的官方通道。企业客户要交付的正是这条链路——本机/内网服务不暴露公网端口，由 FDE2E
边缘域名 `https://<slug>-<username>.site.fde2e.com` 经 site.worker 转到生产 frps 数据面，
再由用户本机 frpc 回到本地服务。

本 change 是 S3「网络传输服务」，一次做到底：**tunnel.worker 控制面**（通道模型、服务令牌
API、配额、审计、健康）＋**生产 frps 数据面**（独立容器、vhost/subdomain、每通道令牌、
frps server plugin 鉴权、部署/回滚资产）＋**hive 通道管理 UI**＋**omni「官方通道」集成契约**
（本期只给精确 diff 建议，不动 omni 仓）。

硬约束：价格永不入 schema；每通道令牌只存哈希、绝不入日志/文档明文示例；UI 只用 shadcn
官方一手件；生产 frps 与既有 dev frps（13600/13601）完全隔离。

## What Changes

- **新控制面 `apps/tunnel-worker`（Node 24 + TS + Hono，同 pnpm workspace）**
  - 迁移 `db/migrations/0001_tunnel_channels.sql`：`tunnel_channels`（user_id/username/
    slug/subdomain/proxy_name/fqdn/token_hash/target_host/target_port/status/expires_at/
    created_at/revoked_at）+ `tunnel_events`（append-only 审计）。
  - 服务令牌 API（HMAC，`TUNNEL_SERVICE_SECRET`）：`POST /api/channels`（创建并同步
    site.worker `target_kind='channel'` 路由）、`GET /api/channels`（对账/运维清单）、
    `DELETE /api/channels/:id`（幂等吊销）；`GET /healthz`。
  - 每通道令牌：32 字节随机、只返回一次、库内只存 SHA-256 哈希；frps server plugin
    `POST /frps/plugin`（Login/NewProxy）：用通道令牌校验通道归属与 proxy 的
    name/subdomain——frps 不设全局 token（frp 的 auth.token 同时是控制连接加密密钥，
    无法 per-channel），TLS 承担传输加密，认证完全由 plugin 完成。
    用户 frpc 只持有自己的通道令牌。
  - 配额：每账号 active 通道数上限、每账号 24h 创建数上限（事务内 `advisory_xact_lock`
    严格不超限）；过期通道惰性/定时回收（先吊销 site.worker route，再落 expired + 审计）。
  - 审计：`tunnel.channel.create/revoke/expire/reject`、`tunnel.plugin.reject`（无价格字段）。
- **site.worker 通道转发**：`target_kind='channel'` 不再按目标 host 改写 Host，而是
  **保留原始站点 Host**（`<slug>-<username>.site.fde2e.com`）转发到 frps vhost 口；用
  `node:http(s)` 流式代理（Node fetch 会强制覆盖 Host，无法满足 vhost 语义）。
- **hive 代理与 UI**
  - `apps/api`：`GET /api/tunnels/options`、`POST/GET /api/tunnels`、
    `DELETE /api/tunnels/:id`；owner/admin 权限、限流、`tunnel.channel.create/revoke`
    审计（create fail-closed 补偿）；hive → tunnel.worker 服务客户端。
  - `apps/web`：账户中心「通道管理」页（创建向导→一次性展示 frpc 配置＋复制、吊销、状态、
    过期提示）；账户中心/管理侧栏入口；全状态 × 390/1280 × 亮暗截图。
- **生产 frps 数据面（`deploy/tunnel/`）**
  - 独立 frps compose（`fatedier/frps:v0.62.1`，`network_mode: host`）：控制口 13790
    （待 PORT.md 登记/防火墙）、vhost HTTP 18080 仅回环、`subdomainHost=site.fde2e.com`、
    `subdomain` 模式、TLS 强制、frps server plugin 指向 tunnel.worker（每通道令牌认证）；
    与 dev frps 13600/13601 完全隔离。
  - `*.site.fde2e.com` → OpenResty → site.worker → frps vhost（Host 透传）→ frpc → 本地服务；
    `deploy/tunnel/README.md`（上线/防火墙/PORT.md 待登记清单/回滚/对账）；
    `frpc.template.toml` 可直接粘贴进 omni 向导现有 frpc 卡。
- **omni 集成契约**：design 给出「官方通道」一键领取的精确 diff 建议（`scripts/lib/frpc.mjs`
  增加 `subdomain`/`metadatas` 渲染；setup 表单回填 serverAddr/serverPort/tls/
  customDomain/channelId/channelToken）；本期不修改 omni 仓。
- **端到端实证**：docker compose 起 frps + frpc + 回显服务；经 hive 创建通道 →
  `curl -H 'Host: <slug>-<user>.site.fde2e.com'` 经 site.worker → frps → frpc → 回显 200；
  吊销 → 404；配额/审计断言。

## Impact

- 本仓 `fde2e-hive-v0`：新增 `apps/tunnel-worker`、`packages/shared` 小扩展、
  `apps/site-worker` 通道代理、`apps/api` 隧道代理、`apps/web` 通道页、`deploy/tunnel/`、
  新测试库 `hive_test_tunnel`；根 `package.json` 脚本与 README。
- 不改其他仓、不改 omni 仓；生产 DNS/证书/容器实际执行归 S6（本 change 交付资产与步骤）。
- 新依赖：无新增第三方运行时依赖（复用 Hono/pg/zod；site.worker 用 Node 内置 http/https）。
- 兼容性：既有 upstream 路由行为不变；`user_domains` 表不变；既有测试零回归。
- 数据：只新增 tunnel 自有表；迁移不触碰既有表；`tunnel_channels` 无价格/套餐字段。

## Non-Goals

- 不做 WebSocket/HTTP2 升级代理（site.worker 仍不代理 Upgrade；另立 change）。
- 不做 TCP/UDP 端口型通道（本期只做 HTTP vhost 域名通道）。
- 不做自动 DNS 写入/证书签发（S6 执行），不做 frpc 二进制分发/自动更新。
- 不做价格、计费、套餐、发票（价格永不入 schema；只做客观审计与配额事实）。
- 不做 omni 仓代码改动；只交付可执行 diff 契约。
- 不做多 frps 集群/跨区调度；生产单 frps 实例 + 独立 vhost 口，横向扩展另立。
