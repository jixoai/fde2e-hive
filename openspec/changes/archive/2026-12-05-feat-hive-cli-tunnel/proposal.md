# Proposal: feat-hive-cli-tunnel（隧道统一命名 + CLI 直连）

## Why

Hive 的公网暴露资源现在叫「接入点（endpoints）」，但用户真正理解的概念是「隧道」——
与 Cloudflare Tunnel 同一心智模型；「接入点」既不指客户端也不指数据面，创建后还要再装
frpc 才能连通，体验断裂。同时 `hive` CLI 只有「取凭据 + 手抄 frpc 配置」的间接路径，
用户必须离开 CLI 去装/跑外部 frpc，作为 API-first 产品的 CLI 平价不成立。

本 change 做两件事：

1. **术语统一**：接入点 → 隧道，参考 Cloudflare Tunnel 命名；`endpoints` 的用户面、
   API 路径、operationId、CLI 命令、React 路由、类型与文案全部换成 `tunnels`。
2. **CLI 直连**：`hive tunnels connect <id>` 在进程内启动官方 frp client（v0.62.x，与生产
   frps 对齐），一条命令完成端口转发；frpc 仍保留为备用方案（`--config-out`）。

Hive 未正式发布，按 Alpha 零兼容红线：旧 `endpoints` 路径/命令/文案不做兼容层。

## What Changes

- **BREAKING（用户面）**：`/api/endpoints` → `/api/tunnels`；operationId `endpoints-*` →
  `tunnels-*`；CLI `hive endpoints ...` → `hive tunnels ...`；React `/endpoints` → `/tunnels`；
  OpenAPI schema `Endpoint*` → `Tunnel*`；能力/令牌作用域 `endpoints:*` → `tunnels:*`；
  文案「接入点」→「隧道」。
- **BREAKING（数据库）**：`endpoints` → `tunnel_endpoints`（刻意**不**复用历史 legacy
  `tunnels` 表名，理由见 design.md）；`endpoint_headers` → `tunnel_endpoint_headers`；
  审计事件 `endpoint.*` → `tunnel.*`；能力目录旧 `tunnels:*`（通道时代遗留）先清退再
  接管新 slug。
- **CLI 新能力**：`hive tunnels connect <id>`：
  - 从 `GET /api/tunnels/{id}/credentials` 取令牌与 frpc 配置，用 frp 官方配置加载器解析，
    **进程内**启动 `github.com/fatedier/frp/client`（不 exec 外部 frpc、不落盘令牌）；
  - `--local-host` / `--local-port` 覆盖本机目标（默认用隧道登记的目标）；
  - 打印公网地址与连接状态，Ctrl-C 优雅退出；
  - 断线重连、令牌轮换、停用/过期时给可执行的人话错误与建议；
  - `--config-out`（frpc 备用）继续保留在 `credentials`/`rotate-token` 上。
- **UI**：隧道列表/详情改名并新增「复制连接命令」（`hive tunnels connect <id>`，不含令牌）
  与「frpc 备用」说明；模式文案区分「HTTP 隧道（代理，无客户端）」与「客户端隧道」。
- **CLI/API 平价**：连接命令只复用既有只读 API（detail + credentials），不新增服务端操作；
  `hive gen`/`hive spec check`/`hive spec lint-cli` 全部重跑。

## Capabilities

### New Capabilities

- `tunnels`：统一的公网暴露资源（HTTP 隧道/代理 + 客户端隧道），取代原 `endpoints` 能力，
  含命名、路由、带宽、过期/吊销、凭据与 CLI 直连的行为契约。

### Modified Capabilities

- `hive-cli`：命令路径从 `hive endpoints ...` 改为 `hive tunnels ...`；新增「隧道直连
  （进程内 frp client）」要求。
- `endpoints`：整个能力被 `tunnels` 取代，旧要求全部 REMOVED（含迁移说明）。

## Impact

- 服务端：`server/internal/httpapi/resources_endpoints.go`（更名 `resources_tunnels.go`）、
  `cli_operations.go`、`overview.go`、`security.go` 作用域白名单；`server/internal/edge/site`
  与 `server/internal/edge/tunnel` 的存储查询命名与文案；`server/internal/humanize` 审计词典。
- 数据库：新增 `server/db/migrations/0020_tunnels.sql`（重命名表/索引/列、能力与作用域迁移、
  审计事件改写）；`server/internal/db/queries/*.sql` 与 sqlc 生成物重生成。
- CLI：`cli/internal/cmd/endpoints*.go` → `tunnels*.go`；新增 `connect` 命令与
  `cli/internal/tunnelclient`（frp client 进程内封装）；`cli/go.mod` 新增 `frp v0.62.1`。
- Web：`apps/web/src/lib/endpoints.ts` → `tunnels.ts`、`routes/endpoints*` → `tunnels*`、
  `lib/api.ts`/`hooks.ts`/导航/命令面板/审计与能力词典全部换名。
- 文档：`cli/README.md`、`docs/cli-parity.md`、`deploy/tunnel/README.md`、根 `README.md`
  与 `openspec/specs`。
- 契约产物：`server/api/openapi.json`（`hive spec emit`）、
  `cli/internal/cmd/operations_generated.go`（`hive gen`）。

## Non-goals

- 不新增服务端隧道类型（UDP/HTTP2 等）；不改变 frp 数据面协议。
- 不把 frp 的 `metadatas.channelId/channelToken` 键改名（部署模板/插件的数据面契约，
  见 design.md「契约例外」）。
- 不做 `endpoints` 的兼容视图/别名命令/旧路径 308（Alpha 零兼容）。
- 不引入 Cloudflare 依赖；「参考命名」仅指产品语义。
