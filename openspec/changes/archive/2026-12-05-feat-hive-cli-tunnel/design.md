# Design: feat-hive-cli-tunnel（隧道统一命名 + CLI 直连）

## 0. 结论摘要

| 决策 | 结论 | 理由 |
|---|---|---|
| 资源名 | 隧道（Tunnel），参考 Cloudflare Tunnel | Owner 原话：接入点不直观；用户心智＝「把本机端口接到公网」 |
| API 路径 | `/api/tunnels` | 用户面/API/CLI/UI 同名，一套词贯穿 |
| operationId | `tunnels-*` | 与路径同源，CLI 生成物 `hive tunnels ...` |
| DB 表 | **`tunnel_endpoints`**（不复用 `tunnels`） | 见 §2 |
| 关联表 | `tunnel_endpoint_headers` | 同上；列 `endpoint_id` → `tunnel_id` |
| 能力/令牌作用域 | `tunnels:read` / `tunnels:write` / `tunnels:release` | 服务端白名单与前端字典同源 |
| 审计事件 | `endpoint.*` → `tunnel.*`；`target_kind=endpoint` → `tunnel` | 事件词典与目标类型同步换词 |
| 数据面契约 | frp `metadatas.channelId/channelToken`、proxy 名 `tunnel-<id>`、`channels` 文案**不改** | 见 §6「契约例外」 |
| CLI 直连 | 进程内 `github.com/fatedier/frp/client`（v0.62.1） | 与生产 frps v0.62.1 对齐；不 exec 外部 frpc |
| 命令入口 | `hive tunnels connect <id>` | 一条命令完成转发；`credentials` 保留 frpc 备用 |

## 1. 命名映射（一次到底，不留双词）

| 旧 | 新 |
|---|---|
| `接入点`（用户文案） | `隧道` |
| `/api/endpoints` | `/api/tunnels` |
| `endpoints-list/options/get/create/update/revoke/release/rotate-token/credentials/bandwidth-get/bandwidth-update` | `tunnels-*`（一一对应） |
| `hive endpoints <verb>` | `hive tunnels <verb>` |
| React `/endpoints`、`/endpoints?mode=…` | `/tunnels`、`/tunnels?mode=…` |
| TS `Endpoint*` / `EndpointsOptions` / `EndpointBandwidth` | `Tunnel*` / `TunnelsOptions` / `TunnelBandwidth` |
| Go `endpointRecord/DTO/...` | `tunnelRecord/DTO/...` |
| `endpoints:read/write/release` | `tunnels:read/write/release` |
| `endpoint.create|update|revoke|release|token.rotate|credentials.reveal|bandwidth.update` | `tunnel.*` |
| `target_kind="endpoint"` | `target_kind="tunnel"` |
| `endpoint_headers` | `tunnel_endpoint_headers` |
| `endpoints`（表） | `tunnel_endpoints` |

不做：旧 `hive endpoints` 别名、旧 `/api/endpoints` 路由、旧 `/endpoints` 308、旧 TS 别名。
Alpha 零兼容是项目红线；Hive 未发布，破坏性改名不产生用户迁移负担。

## 2. DB 表名：`tunnel_endpoints` 而不是 `tunnels`

三条候选：

1. **保留 `endpoints`**：零迁移成本，但表名/索引/查询与全新的对外词汇脱节，后续每个开发者
   都要在脑中做一次翻译；违背「术语一次到底」。
2. **迁移到 `tunnels`**：与用户词完全一致，但 `tunnels` 是**历史 legacy 表名**（0001 baseline
   的「内网穿透通道」模型，0004 已 `DROP TABLE tunnels`；0004 的 Down 段与
   `migrate_test.go::TestBaselineTablesAndIndexes` 仍显式断言 `tunnels` 必须不存在）。
   复用该名会让「legacy 表已删除」的门禁失去判别力，也会让旧备份/旧文档/旧审计引用产生歧义。
3. **`tunnel_endpoints`**：既贴合新词（tunnel），又与历史 legacy 名可区分；查询名保持
   `...TunnelEndpoint...` 的可读性；`DROP TABLE IF EXISTS tunnels` 门禁继续有效。

选 3。迁移里同时 `ALTER TABLE endpoints RENAME TO tunnel_endpoints`（保留数据/索引），
并把所有索引前缀改名为 `tunnel_endpoints_*`。

**冲突规避**：迁移首行 `DROP TABLE IF EXISTS tunnels`（幂等，正常情况下 legacy 已删），
再重命名 → 即使某个环境残留 legacy `tunnels` 也不会与目标名冲突。

## 3. 迁移策略（0020_tunnels.sql）

单迁移完成 schema + 目录 + 历史审计换词，Up 可重复执行（`IF EXISTS`/`ON CONFLICT`）：

1. `DROP TABLE IF EXISTS tunnels;`（legacy 冲突保险）
2. `ALTER TABLE endpoints RENAME TO tunnel_endpoints;`
3. `ALTER TABLE endpoint_headers RENAME TO tunnel_endpoint_headers;`
   `RENAME COLUMN endpoint_id TO tunnel_id;`
4. 索引改名：`endpoints_active_fqdn_uq` → `tunnel_endpoints_active_fqdn_uq` 等（全部 8 个）。
   约束名（CHECK）同步改名，便于错误信息与 schema dump 可读。
5. 能力目录：
   - 删除 legacy 通道能力 `tunnels:read`/`tunnels:write`/`tunnels:revoke` 与 `tunnels` 组；
     若有 `capability_grants`/`invites.grant_slugs` 引用，先迁移到新 slug（`revoke` → `release`）。
   - 插入 `tunnels` 组与 `tunnels:read`/`tunnels:write`/`tunnels:release`（与旧 endpoints 三项
     语义逐一对应）。
   - `endpoints` 组与 `endpoints:*` 定义删除。
6. 历史审计换词：`UPDATE audit_events SET event_type = replace(event_type,'endpoint.','tunnel.'),
   target_kind = 'tunnel' WHERE event_type LIKE 'endpoint.%' OR target_kind = 'endpoint';`
   同一迁移内 `UPDATE usage` 依赖的 `meta->>'endpointId'` 只做键名说明，不改历史 JSON（只增不改语义）。
7. `usage.sql` 里按事件类型统计的 `endpoint.create` → `tunnel.create`（查询侧同步）。

Down 段按相反顺序恢复（重命名回 `endpoints`、能力目录回滚、审计 `tunnel.` → `endpoint.`）。

## 4. 服务端

- `resources_endpoints.go` → `resources_tunnels.go`；DTO/类型/函数统一 `Tunnel*`，
  路径 `/api/tunnels`，tags `["resources","tunnels"]`，operationId `tunnels-*`。
- `cli_operations.go`：11 条映射改 `hive tunnels ...`。
- `security.go`：`tokenScopeOrder` 改 `tunnels:read|write`；`requireScope` 调用点同步。
- `overview.go`：`domainsActive/tunnelsActive` 字段改名 `proxyTunnelsActive/clientTunnelsActive`，
  metric key `tunnels`；`domains` key 删除（Alpha 零兼容）。
- `edge/tunnel`（frps 插件）与 `edge/site`（网关）：表名/查询名换新；插件**对外文案**
  （reject reason）统一说「隧道」，因为最终会回显到用户终端；frp 配置键（§6）不动。
- `humanize`：`tunnel.create|update|revoke|release|token.rotate|credentials.reveal|bandwidth.update`。
- 审计 `TargetKind` 统一 `"tunnel"`；`meta` 键 `endpointId` → `tunnelId`（新事件），历史事件保留原键。

## 5. CLI 直连（`hive tunnels connect`）

### 5.1 数据流

```text
hive tunnels connect <id> [--local-host H --local-port P] [--config-out PATH]
  ├─ GET /api/tunnels/{id}            → mode/protocol/fqdn/frps/publicUrl/status
  ├─ (proxy 模式直接拒绝，给「HTTP 隧道没有客户端」的人话)
  ├─ GET /api/tunnels/{id}/credentials → token + frpcToml（no-store，服务端写审计）
  ├─ frp config.LoadClientConfig        → 官方加载器解析服务端渲染的 TOML（含 token）
  ├─ 覆盖 localIP/localPort（--local-host/--local-port）
  ├─ frp client.NewService + Run(ctx)   → 进程内启动；日志转 stderr（Debug 才详细）
  └─ 状态轮询 StatusExporter().GetProxyStatus(proxyName) → 打印公网地址/在线状态
```

**不 exec 外部 frpc**：`frp v0.62.1` 的 `client.Service` 是库入口，与生产 frps 同版本；
`exec` 会引入 PATH/版本漂移与令牌经 argv/临时文件泄露的风险。

**令牌处理**：令牌只存在于内存中的 frp 配置对象；不打印、不写文件（除非用户显式
`--config-out`，且为 frpc 备用路径，0600）。`--debug` 也只打印请求元数据。

### 5.2 错误与提示（人话矩阵）

| 场景 | 检测点 | 输出 |
|---|---|---|
| 代理/HTTP 隧道（无客户端） | detail `mode=proxy` | 「这是 HTTP 隧道：Hive 直接转发上游，无需客户端」，附 `hive tunnels get <id>` |
| 隧道路由已停用/过期 | detail `status != active` | 「隧道已停用/过期，先 `hive tunnels update`/新建」 |
| 令牌无效 | frp login `invalid_token` | 「令牌已被轮换或隧道已停用」+ 建议 `hive tunnels credentials` 重新取配置 |
| 隧道停用/过期 | frp login `channel_inactive/expired` | 「隧道已停用或过期」+ 控制台/CLI 修复命令 |
| 账号停用 | `account_disabled` | 「账号已停用，请联系管理员」 |
| 目标不可达 | 首次数据连接失败 | 「本机 <host:port> 没有服务在监听；用 `--local-port` 指定正确端口或先启动服务」 |
| 断线 | control 断开 | 「与 frps 断开，正在重连（最多 N 秒）」；重连成功后打印恢复 |
| Ctrl-C | signal ctx | 打印「已断开」并 **exit 0**（用户主动停止不是失败） |

`frp` 自身会重连（`keepControllerWorking` 指数退避），CLI 只在状态变化时打印，不逐条镜像日志。

### 5.3 输出

```text
隧道 my-app-alice.site.fde2e.com
  公网地址  https://my-app-alice.site.fde2e.com
  本地目标  127.0.0.1:8788
  客户端    hive 内置 frp client v0.62.1 → tunnel.fde2e.com:13600
  状态      已连接（Ctrl-C 断开）
```

`-o json` 输出机器可读状态（internet 地址/状态/重连次数），供脚本探测。

### 5.4 依赖与构建

- `cli/go.mod` 增加 `github.com/fatedier/frp v0.62.1`；`go.sum` 随之扩大（约 200 行）。
- CLI 仍只依赖公共 HTTP 契约 + frp 官方库，不 import server internals。
- `--config-out`（既有）继续写 frpc TOML 备用；README 明确两条路径。

## 6. 契约例外（刻意不换的标识）

这些是 **frp 数据面协议键**，不是 Hive 用户词汇，改名会破坏已部署 frps 插件/模板：

- `metadatas.channelId` / `metadatas.channelToken`（frps server plugin 读取的键）。
- frp proxy 名 `tunnel-<id>`（frps NewProxy 校验/审计名；保持稳定）。
- frps 插件内部对 frp 的 reject 文案已是「通道」→ 本 change **改**为「隧道」（用户可见），
  但 `channelId` 键名不变（协议键）。
- `deploy/tunnel/frpc.template.toml` 的占位键与 `channelId` 注释保留。

## 7. UI（Web）

- `/tunnels` 列表/详情/创建向导全部换词；模式徽章：
  - `proxy` → 「HTTP 隧道」+ 副标「代理（无客户端）」
  - `tunnel` → 「客户端隧道」+ 副标「FRPC」
- 详情「连接」页新增两块：
  1. **复制连接命令**：`hive tunnels connect <id>`（不含令牌），旁边说明「本机无需安装 frpc」；
  2. **frpc 备用**：`hive tunnels credentials <id> --config-out <path>` + 一键复制 frpc 配置（既有）。
- 五态：加载/空/错误/权限不足/成功（既有骨架保留，文案换隧道）。
- 保留 frpc 令牌打码/审计提示（不改语义）。

## 8. 风险与回滚

- **迁移可回滚**：0020 的 Down 用于本地 reset（表/索引/能力定义/已知审计事件类型可还原）；
  授权数组经多代同名 slug 合并后无法逐行还原，**生产回滚以部署前 pg_dump 为准**；
  迁移冲突用 `IF EXISTS` + 首行 drop legacy。
- **既有限制（不在本 change 扩大）**：凭据回显只要求 `tunnels:read`，只读令牌可接管隧道；
  浏览器会话的隧道读写仍只靠 owner/admin + token scope，没有 capability 门控。两条都是
  `endpoints` 时代遗留，转入后续 hardening，不在本次改名中改变授权语义。
- **frp 版本漂移**：pin `v0.62.1`（与 `deploy/tunnel/docker-compose.frps.yml` 同版本）；
  升级 frps 时必须同步升级 CLI 依赖（写入 tasks 的验收项）。
- **二进制体积**：frp client 引入 k8s/quic 等间接依赖，CLI 体积上升；可接受（CLI 不是
  轻量 shim，而是直连客户端）。
- **令牌内存暴露**：只在进程内存；不写日志/不写文件；`--config-out` 显式且 0600。
- **回滚**：`git revert` 迁移 + 代码；数据面无变化（frps 插件协议键未动）。
