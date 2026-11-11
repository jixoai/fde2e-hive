# Hive Go 切换 Runbook（C 阶段）

> 目标：把生产从 Node 实现一次性切到 Go 实现，切完**删除全部 Node 后端**。
> 判据：前端所有调用端点在 Go 上 E2E 全绿；RSS 硬门达标；回滚窗口 1 周。

## 0. 前置门（缺一不切）

- [ ] 四个处理器切片 + 隧道插件切片已合并到 `feat/go-rewrite`。
- [ ] `go test ./... -count=1`（含 `TEST_DATABASE_URL` 真库用例）全绿。
- [ ] `spec emit` 后 `api/openapi.json` 与实现零漂移（`hive spec check`）。
- [ ] 前端契约 E2E：登录→工作台→账号→能力→域名→通道→TURN→审计→令牌→邀请→设置→改密，全部 200/业务码正确。
- [ ] 浏览器源校验：跨源写请求 403，同 Host 放行。
- [ ] RSS 硬门（staging 实测）：`api ≤25MiB`、`dataplane ≤25MiB`、合计 ≤50MiB。
- [ ] HTML E2E 报告：`.agents/reports/hive/go-cutover/report.html`，公网链接已交付。

## 1. 构建与投递（本机，生产机零编译）

```bash
cd server
go build -trimpath -ldflags="-s -w -X main.version=$TAG" ./cmd/hive
go build -trimpath -ldflags="-s -w -X main.version=$TAG" ./cmd/hive-worker

cd <repo根>
docker buildx build --platform linux/amd64 -f deploy/hive/Dockerfile.go -t fde2e/hive:$TAG --load .
docker save fde2e/hive:$TAG | gzip -1 | ssh fde2e-cloud 'gunzip | docker load'
```

服务器只做 load + `docker compose up -d`，不 build。

## 2. 数据库（greenfield，破坏性）

```bash
# 服务器（compose 内一次性执行）
docker compose -f deploy/hive/docker-compose.go.yml run --rm --entrypoint /usr/local/bin/hive api migrate
# 管理员（凭据以本机 .env 为真源；脚本 deploy/hive/sync-admin.sh 可复用）
docker compose ... run --rm -e ADMIN_USERNAME -e ADMIN_PASSWORD --entrypoint /usr/local/bin/hive api bootstrap-admin
```

旧 Node 库不迁移（Owner 已授权破坏性更新）；切换前对旧库做一次 `pg_dump` 快照，仅作保险。

## 3. 切换顺序（停机窗口 ≤3 分钟）

1. `docker compose -f deploy/hive/docker-compose.yml down`（Node 栈）。
2. `docker compose -f deploy/hive/docker-compose.go.yml up -d`（Go 栈；pg 卷沿用）。
3. 断言：`curl 127.0.0.1:8804/healthz`、site 网关 `:8805/healthz`、frps dashboard `:17001/healthz`。
4. 公网 smoke：`https://hive.fde2e.com/login` 登录、`/api/overview` 200、静态站 Host 路由正常。
5. **前端目录注意**：OpenResty 的 root 是容器内 `/www/hive/web`，宿主实路径
   `/opt/1panel/apps/openresty/openresty/www/hive/web`（不是 `/opt/fde2e/hive/web`）。
5. 存量旧镜像保留（`docker images | grep hive-`），一周内可回滚。

## 4. 回滚

- `docker compose -f docker-compose.go.yml down` → `docker-compose.yml up -d`（旧镜像与旧库快照）。
- 回滚只用于事故止损；切换后新产生的数据不保证能被 Node 版读取（破坏性更新）。

## 5. 切换后清理

- [ ] `apps/{api,site-worker,tunnel-worker,webrtc-worker,cli}` 删除（旧迁移 0001–0006 一并删除）。
- [ ] Node 镜像清理：`docker rmi` 四个 `hive-*` 镜像 + `fde2e/omni-coturn`（如无他用）。
- [ ] `deploy/hive/Dockerfile.{api,site-worker,tunnel-worker,webrtc-worker}` 与 Node compose 归档到 `attic/`。
- [x] `deploy/hive/deploy-go.sh` 承接日常发布（本机构建→load→up；带 `--skip-web`）。
- [ ] `openspec/changes/hive-go-rewrite` 勾选 C1–C6 → archive。
- [ ] 主仓指针跟进 + `.agents/docs/PROJECT-MAP.md` / `E2E-REPORTS.md` 更新。

## 5.1 切换实绩（2026-11-11 20:35–20:55）

- 栈：pg + api + dataplane + frps，全部 healthy；镜像 29.2MB（Node api 866MB / worker 各 538MB）。
- 公网：home/login/login/me/catalog/accounts/audit/domain-options 8/8 200；前端 bundle `index-C5H3PokB.js`。
- 内存：宿主 `ps` 实测 api ≈5MiB、dataplane ≈4MiB；MemAvailable 240MB → 420MB。
- 真实 frps 已注册 Go 插件（`tunnel-channel-auth`）。
- 遗留：`site.worker`/`webrtc.worker`/`auth.worker` vhost 已无对应服务（边缘清理随下一 change）。

## 6. 已知不在本次切换范围（明确登记）

- SSE `/api/events`（控制台当前无实时订阅需求；后续 change 补齐）。
- 登录限流（Node 有；Go 侧作为后续安全切片，切换前用 OpenResty 层限流兜底）。
- 管理端改角色端点（前端当前无入口）。
- TURN 的 TLS/DTLS（生产 coturn 一直 `--no-tls`）。
