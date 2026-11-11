# Hive Node 后端归档（2026-11-11 切换）

生产已切换到 Go 实现（`server/` + `deploy/hive/docker-compose.go.yml`）。本目录是退役的 Node 实现与
其工具链，仅作历史参照，**不参与构建/测试/部署**。

| 归档项 | 原路径 | 说明 |
|---|---|---|
| `apps/api` / `site-worker` / `tunnel-worker` / `webrtc-worker` | `apps/*` | Hono/better-auth + 三个 worker；已由 `server/` 的 api 与 dataplane 替代 |
| `db/migrations` | `db/migrations` | 旧 0001–0006；Go 基线在 `server/db/migrations`（迁移 0001/0002/0003/0009/0010） |
| `Dockerfile.*` / `docker-compose.node.yml` | `deploy/hive/*` | Node 镜像与栈定义；生产现用 `deploy/hive/Dockerfile.go` / `docker-compose.go.yml` |
| `deploy.sh` / `init-env.mjs` | `deploy/hive`、`scripts/` | Node 构建/环境初始化；Go 侧用 `hive migrate` / `bootstrap-admin` 与环境变量 |
| `emit-openapi.ts` / `check-spec-coverage.mjs` / `scripts-tests` | `scripts/` | Node 契约管线；Go 侧唯一门是 `hive spec check`（`server/api/openapi.json`） |
| `tunnel-e2e` | `deploy/tunnel/e2e` | Node 隧道联调脚本；Go 的 frps/frpc 联调已在 change 内记录 |

回滚（如需）：恢复本目录内容到原路径 → 重新构建 Node 镜像 → 用归档的 compose 起栈 → 恢复切换前数据库快照
（服务器 `/opt/fde2e/hive/backup/hive-db-pre-go-*.sql.gz`）。
