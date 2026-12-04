# Tasks: feat-hive-cli-tunnel

## 0. 术语与契约

- [x] 0.1 命名映射定稿（design.md §1）：接入点→隧道；endpoints→tunnels 全覆盖（API/CLI/UI/类型/文案）
- [x] 0.2 契约例外清单固化（design.md §6）：frp `metadatas.channelId/channelToken`、proxy 名 `tunnel-<id>` 不改
- [x] 0.3 OpenAPI drift + CLI parity lint 在改动前后各跑一次基线

## 1. Schema 与查询

- [x] 1.1 新增 `server/db/migrations/0020_tunnels.sql`：
      - 首行 `DROP TABLE IF EXISTS tunnels`（legacy 名冲突保险）
      - `endpoints` → `tunnel_endpoints`；`endpoint_headers` → `tunnel_endpoint_headers`（列 `endpoint_id` → `tunnel_id`）
      - 索引/约束改名 `tunnel_endpoints_*`
      - 能力目录：删 legacy `tunnels` 组与旧 `tunnels:*`（用 `capability_grants`/`invites.grant_slugs` 引用时先迁移）；
        删 `endpoints` 组与 `endpoints:*`；插 `tunnels` 组与 `tunnels:read|write|release`
      - 历史审计 `event_type`/`target_kind` 换词（`endpoint.*` → `tunnel.*`）
      - Down 为本地 reset 尽力回滚：表/索引/能力定义/已知审计事件类型；授权数组不保证
        逐行精确，生产回滚用部署前 pg_dump
- [x] 1.2 更新 `server/internal/db/queries/endpoints.sql` → `tunnels.sql`（查询名 `...Tunnel...`，表名/列名换新）
- [x] 1.3 `usage.sql`/`overview.sql`/`turn_credentials.sql` 的表名与事件类型同步
- [x] 1.4 `sqlc generate` 重生成 `server/internal/db/sqlcgen/*`
- [x] 1.5 `migrate_test.go` 期望表/索引/门禁断言改为 `tunnel_endpoints`；补「legacy `tunnels` 仍不得存在」断言

## 2. 服务端 API 与域

- [x] 2.1 `resources_endpoints.go` → `resources_tunnels.go`：DTO/类型/函数 `Tunnel*`，路径 `/api/tunnels`，operationId `tunnels-*`
- [x] 2.2 `cli_operations.go`：11 条 `hive tunnels ...` 映射
- [x] 2.3 `security.go` 作用域白名单 `tunnels:read|write`；所有 `requireScope` 调用点同步
- [x] 2.4 `overview.go`：metric/字段换词（proxy/client 隧道），删除 `domains` metric
- [x] 2.5 `humanize` 审计词典 `tunnel.*`；审计 `TargetKind="tunnel"`、新事件 meta `tunnelId`
- [x] 2.6 `edge/site` 与 `edge/tunnel` 存储查询/文案换词（插件 reject 文案说「隧道」）
- [x] 2.7 `hive spec emit` 重生成 `server/api/openapi.json`；`hive spec check` 通过
- [x] 2.8 服务端单测/集成测试全量换词并回归

## 3. CLI

- [x] 3.1 `cli/internal/cmd/endpoints*.go` → `tunnels*.go`，命令组 `hive tunnels`
- [x] 3.2 新增 `cli/internal/tunnelclient`（进程内 frp client 封装）：
      - `frp v0.62.1` 依赖（与生产 frps 同版本）
      - 配置来源＝`GET /api/tunnels/{id}/credentials` 渲染的 frpc TOML，走官方 `config.LoadClientConfig`
      - `--local-host/--local-port` 覆盖；不写盘、不打印令牌
      - 状态轮询 `StatusExporter().GetProxyStatus`；Ctrl-C 优雅退出 exit 0
- [x] 3.3 新命令 `hive tunnels connect <id>`，人话错误矩阵（design.md §5.2）
- [x] 3.4 `hive gen` 重生成 `operations_generated.go`；`hive gen --check` 通过
- [x] 3.5 CLI 单测：命令树、参数校验、错误映射、connect 的 fake frp client 单测

## 4. Web

- [x] 4.1 `lib/endpoints.ts` → `lib/tunnels.ts`；`api.ts`/`hooks.ts` 类型与路径换词
- [x] 4.2 `routes/endpoints-page.tsx` + `routes/endpoints/*` → `routes/tunnels-page.tsx` + `routes/tunnels/*`
- [x] 4.3 路由 `/endpoints` → `/tunnels`；导航/命令面板/审计图示/能力词典换词
- [x] 4.4 详情新增「复制连接命令」`hive tunnels connect <id>`（不含令牌）+ frpc 备用说明
- [x] 4.5 模式文案：HTTP 隧道（代理，无客户端）/ 客户端隧道（FRPC）
- [x] 4.6 五态（加载/空/错/权限不足/成功）保持；单测更新

## 5. 文档

- [x] 5.1 `cli/README.md` 命令表/示例/错误表换词；新增 connect 章节与 frpc 备用说明
- [x] 5.2 `docs/cli-parity.md`、`deploy/tunnel/README.md`、根 `README.md` 换词
- [x] 5.3 OpenSpec 主 spec：新增 `tunnels`；移除 `endpoints`；`hive-cli` 修改

## 6. 验证

- [x] 6.1 `pnpm api:spec:check` + `pnpm lint:cli` + `pnpm test:cli` + `pnpm test:web` + `pnpm typecheck`
  - 2026-12-03 集成复跑：全部 exit 0；web 53 文件/525 用例，CLI vitest 13 文件/129 用例。
- [x] 6.2 `cd server && gofmt -l . && go vet ./... && go test ./...`
  - 2026-12-03 集成复跑：`go test ./...`（临时 Postgres）全部包 ok；
    `cd cli && go test ./...` 全部包 ok。
  - rebase 到 `0a72eee` 后修复：迁移引用 `invite_registrations`；测试响应键 `tunnel`、
    审计事件 `tunnel.credentials.reveal`、能力目录 11 组/28 项。
- [x] 6.3 真实 frps E2E：本地起 frps v0.62.1 + 插件/DNS 假替身，`hive tunnels connect` 公网回环
      （环境不允许时写明限制，用单测/fake 证据替代）
  - 2026-12-03 实测通过：本地构建 `frps 0.62.1`，`HIVE_TUNNEL_E2E=1 HIVE_FRPS_BIN=... go test
    ./internal/tunnelclient -run TestRunAgainstLocalFrps` → PASS（0.42s，HTTP body 回环）。
  - 同轮修复测试自身的两个假绿点：frps 未读取 `FRPS_*` 环境变量（改传 `-c frps.toml`）、
    `waitFor` 超时不失败（改为 `t.Fatalf`）。修复前该 E2E 实际是稳定失败。
- [x] 6.4 提交前 `git status` 干净；提交（不 push/deploy/archive）；报告 commit hash/测试退出码/未完成项
  - 独立复核 P1/P2 已同批修：E2E 真跑、Down 降级说明、CLI 错误矩阵、状态文案/能力标签、
    截图路径、connect 测试去生产化。
  - 集成提交在 `feat/hive-mail-platform` 之上（rebase），下一步 ff 合入并部署。
