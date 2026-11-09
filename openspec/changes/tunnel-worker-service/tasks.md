# Tasks: tunnel-worker-service

> 工作流：COMPACT-WORKFLOW + RemixCode（子代理推进、子代理交叉复核；本项目禁用 Codex）。
> UI 一律 shadcn 官方 registry 一手件；价格永不入 schema；令牌只存哈希；一切产出走 openspec 验收。

## T1 · 共享规则与通道目标校验

- [x] **T1.1 `packages/shared`**：新增通道目标 host/port 校验与规范化、`tunnelProxyName`、
  `tunnelSubdomain` 等纯函数；沿用既有 username/service slug/host 解析。
  - 验收：host 正反例（scheme/path/userinfo/空白/超长）、port 边界单测绿。
- [x] **T1.2 通道迁移**：`apps/tunnel-worker/db/migrations/0001_tunnel_channels.sql`
  （`tunnel_channels`＋active 唯一索引＋过期索引＋`tunnel_events`）；
  `tunnel_schema_migrations` 独立迁移记录。
  - 验收：空库迁移成功、重跑幂等；`hive_test_tunnel` 全量测试可跑。

## T2 · tunnel.worker 控制面

- [x] **T2.1 包与配置**：`apps/tunnel-worker`（Hono/pg/zod，同 workspace）、
  `src/config.ts`（服务密钥/密钥校验/配额/过期/回收间隔）、`src/index.ts`（启动告警、
  reaper、优雅关闭）、`/healthz`（DB 探活）。
- [x] **T2.2 通道域层**：令牌生成/SHA-256 哈希/常量时间比较；创建（配额双检＋
  advisory lock＋site.worker route 先建＋事务落行/审计）、列表（scope/status）、
  吊销（route 先吊销＋状态/审计，失败回滚恢复 route）、过期回收。
- [x] **T2.3 服务 API**：`POST/GET/DELETE /api/channels`（服务签名鉴权、幂等、错误码）；
  审计 `tunnel.channel.create/revoke/expire/reject`；无价格字段。
- [x] **T2.4 frps server plugin**：`POST /frps/plugin/<secret>`（Login/NewProxy）；
  通道令牌校验、过期/吊销拒绝、Login 放行（frps 空 token，TLS 传输加密）、
  NewProxy proxyName/subdomain/proxyType 校验；拒绝审计 best-effort。
  - 验收：集成测试覆盖 create/list/revoke/配额/冲突补偿/审计/plugin 允许与拒绝/过期。

## T3 · site.worker 通道转发

- [x] **T3.1 channel 分支**：`target_kind='channel'` 用 `node:http(s)` 流式代理，
  Host 保真（原始站点 Host），XFF/XFH 正确，hop-by-hop 过滤，30s 超时，abort 透传，
  502/504 品牌页；upstream 分支行为不变。
- [x] **T3.2 测试**：channel 路由 Host 保真/路径查询 body/502/504/吊销 404；
  既有 26 项不回归。

## T4 · hive 代理

- [x] **T4.1 客户端**：`apps/api/src/domain/tunnelWorker.ts`（HMAC 签名 create/list/revoke、
  超时、错误映射；未配置 503）。
- [x] **T4.2 路由**：`GET /api/tunnels/options`、`POST/GET /api/tunnels`、
  `DELETE /api/tunnels/:id`；owner/admin 权限、admin all、proxy 限流、frpc TOML 生成。
- [x] **T4.3 审计**：`auth_events` 增 `tunnel.channel.create/revoke`；create 审计失败
  反向 revoke 补偿；revoke 审计失败 500 可重试。
  - 验收：集成测试覆盖 options/create/list/权限/吊销/配额透出/503/审计。

## T5 · hive UI（shadcn 官方件）

- [x] **T5.1 通道管理页**：`/tunnels`（admin 自动 all）列表/空/加载/错误、
  创建对话框（slug 选择＋域名预览＋localIP/localPort＋配额提示）、
  创建成功配置对话框（TOML＋复制＋令牌仅显示一次）、吊销确认、390 sticky 操作列。
- [x] **T5.2 入口**：账户中心「通道管理」按钮；管理侧栏「通道管理」；面包屑标题。
- [x] **T5.3 截图**：构建产物 + mock API，全状态 × 390/1280 × 亮/暗，落
  `.agents/reports/hive/tunnel-worker/shots/` + manifest。

## T6 · 生产 frps 数据面

- [x] **T6.1 `deploy/tunnel/`**：`frps.toml`（env 模板：13790 控制、18080 回环 vhost、
  subdomainHost、token、plugin）、`docker-compose.frps.yml`（独立容器、
  network_mode host、healthcheck、资源上限）、`frpc.template.toml`。
- [x] **T6.2 README**：上线步骤、防火墙、PORT.md 待登记（13790/tcp）、回滚、对账、
  bridge 备选方案、与 dev frps 隔离说明。
- [x] **T6.3 E2E 资产**：`deploy/tunnel/e2e/docker-compose.yml`（frps/frpc/echo）、
  `run-e2e.mjs`（建库/迁移/起服务/创建/curl/吊销/配额/审计/清理）。

## T7 · 测试、E2E 与绿门

- [x] **T7.1 独立测试库**：`TEST_DATABASE_URL=.../hive_test_tunnel pnpm test`；
  既有 API 102／worker 26／web 16 零回归；新增通道/插件/代理/UI 测试。
- [x] **T7.2 typecheck**：`pnpm -r typecheck` 0 错；web build 成功。
- [x] **T7.3 E2E**：docker compose 全链路 PASS（200→吊销 404→配额 409→审计行）；
  报告/证据落 `.agents/reports/hive/tunnel-worker/e2e/`。
- [x] **T7.4 截图**：T5.3 矩阵齐全；无未覆盖新页面。

## T8 · 文档与规格

- [x] **T8.1 README**：根 README 增补 tunnel-worker 起法/端口/迁移/测试/E2E 指针；
  `apps/api/.env.example`/`apps/tunnel-worker/.env.example` 增补变量。
- [x] **T8.2 规格校验**：`openspec validate tunnel-worker-service --strict` 通过；
  tasks 全部勾选。

## 非目标提醒（防蔓延）

- WebSocket/HTTP2 升级代理、TCP/UDP 端口型通道、DNS 自动签发、frpc 分发、
  价格/计费/套餐、omni 仓代码改动、多 frps 集群——均不在本 change（见 proposal Non-Goals）。
