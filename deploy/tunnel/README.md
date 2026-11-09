# deploy/tunnel — 生产 frps 数据面（官方通道）

> change `tunnel-worker-service`（S3 网络传输服务）。控制面是 `apps/tunnel-worker`；
> 本目录只放**生产 frps 容器/配置模板/上线手册**。生产执行归 S6（DNS/证书/防火墙/端口登记）。

## 1. 链路

```
https://<slug>-<username>.site.fde2e.com
  → OpenResty 443（*.site.fde2e.com 证书，S6）
  → site.worker 8805（Host 路由，target_kind='channel'）
  → http://frps:18080（compose 网络内，vhost 不发布宿主；Host 透传）
  → frps 按 subdomain 找 proxy（frps server plugin 校验通道令牌）
  → 用户 frpc（TLS + 通道令牌 + metadatas）
  → <targetHost>:<targetPort>（用户本地服务）
```

生产落位（S6b，2026-11-10）：frps 与 tunnel.worker 都是 `deploy/hive/docker-compose.yml`
的服务（compose 项目 `fde2e-hive`），与 site.worker 同网络——vhost 因此可以**完全不发布宿主**，
site.worker 直接用 `http://frps:18080` 反向代理。`deploy/tunnel/docker-compose.frps.yml` 是
独立栈备选（host 网络；适用于不并入 hive compose 的部署）。

与既有 dev frps（13600/13601）**完全隔离**：独立容器、独立配置、独立 vhost 口；
不读写 dev frps 的配置/进程。

## 2. 端口与登记（PORT.md）

| 端口 | 用途 | 公网 | PORT.md |
|---|---|---|---|
| 13790/TCP | frps 控制口（frpc 登录） | 是（SWAS 已放行） | **已登记 → 在用（S6b）** |
| 18080/TCP | frps vhost HTTP | 否（仅 compose 网络 `frps:18080`） | 不登记（不发布宿主） |
| 17001/TCP | frps dashboard/healthz | 否（127.0.0.1） | 不登记（仅回环） |
| 8807/TCP | tunnel.worker API + frps plugin | 否（127.0.0.1；plugin 走容器网络） | 回环补登（`/opt/fde2e/hive/.env` HIVE_TUNNEL_PORT） |

上线清单（S6，已执行）：

1. DNS：`*.site.fde2e.com` 泛解析指向边缘；`tunnel.fde2e.com` 由 `*.fde2e.com` 泛解析覆盖
   （frpc 的 serverAddr；证书走 DNS-01，见 `deploy/site/certbot/README.md`）。
2. OpenResty：复用 `deploy/site/nginx/site.fde2e.com.conf`（`*.site.fde2e.com` → site.worker）。
3. 防火墙：仅放行 **13790/tcp**；18080/17001/8807 保持回环/容器网络。
4. 生成 plugin 路径秘密：`FRPS_PLUGIN_SECRET=$(openssl rand -hex 24)`；
   两处（frps 的 `FRPS_PLUGIN_PATH` 与 tunnel.worker 的 `FRPS_PLUGIN_SECRET`）必须一致；
   只写部署环境/`.env`（600），禁止入仓库/日志。
5. 生产启动在 hive 栈：`bash deploy/hive/deploy.sh`（幂等补全 `.env` 键 → 构建镜像 →
   tunnel 迁移 → 起 `tunnel-worker`/`frps`）。手工：
   `sudo docker compose --env-file /opt/fde2e/hive/.env -f /opt/fde2e/hive/src/deploy/hive/docker-compose.yml up -d tunnel-worker frps`
6. 健康：`curl -fsS http://127.0.0.1:8807/healthz`；
   `curl -fsS http://127.0.0.1:17001/healthz`；`docker logs fde2e-hive-frps` 看 plugin 注册。
7. tunnel.worker 环境（compose 已接好）：`FRPS_PLUGIN_SECRET`（与 frps 路径段一致）、
   `FRPS_VHOST_URL=http://frps:18080`、`SITE_WORKER_BASE_URL=http://site-worker:8805`。
8. 用 `deploy/tunnel/e2e/` 的本地 compose 先做链路验收，再上生产（S6b 已按生产全链复验）。

### 本地 E2E 端口覆盖（多会话并行）

`pnpm e2e:tunnel` 默认用 15433/15440/15470（api/site/tunnel）与 17000/18080/17001
（frps 宿主回环 publish）。并行会话必须避开他人端口时，用 env 覆盖：
`E2E_API_PORT` / `E2E_SITE_PORT` / `E2E_TUNNEL_PORT` / `E2E_FRPS_CONTROL_PORT` /
`E2E_FRPS_VHOST_PORT` / `E2E_FRPS_DASHBOARD_PORT`；`E2E_TUNNEL_DB` 可换独立库名
（默认 `hive_e2e_tunnel`，跑完自动 DROP）。示例：
`E2E_API_PORT=15471 E2E_SITE_PORT=15472 E2E_TUNNEL_PORT=15473 pnpm e2e:tunnel`。

## 3. 配置要点

- `subdomainHost = "site.fde2e.com"`；用户 frpc 用 `subdomain = "<slug>-<username>"`，
  **不要用 `customDomains`**（frp 明确要求 subdomainHost 非空时 customDomains 不得是其子域）。
- `auth.token` **不设置**：frp 的 auth.token 同时是控制连接加密密钥，per-channel 令牌无法与
  单实例全局 token 同时匹配；认证由 frps server plugin 从 `metadatas.channelId/channelToken`
  校验每通道令牌（只存哈希），传输层由 TLS 保护。
- 生产形态＝hive compose 网络（`deploy/hive/docker-compose.yml`）：容器内
  `vhostHTTPPort=18080`、`proxyBindAddr=0.0.0.0`，但 **compose 不 publish 18080**（宿主零监听、
  公网零暴露）；site.worker 经 `http://frps:18080` 访问。`webServer`（17001）只 publish 到
  `127.0.0.1`。独立栈备选（host 网络）见 `docker-compose.frps.yml`，那里
  `proxyBindAddr=127.0.0.1` 才生效（但 site.worker 跨栈不可达，见 §5）。
- `transport.tls.force = true`；frpc 模板 `transport.tls.enable = true`。
- `[[httpPlugins]] ops=["Login","NewProxy"]` 指向 tunnel.worker；plugin 不可达时 frps 登录失败
  （fail-closed），这是预期行为。

## 4. 回滚

1. 只停官方通道数据面（不影响 dev frps 与其他 hive 容器）：
   `sudo docker compose --env-file /opt/fde2e/hive/.env -f /opt/fde2e/hive/src/deploy/hive/docker-compose.yml stop frps tunnel-worker`
2. 把 OpenResty 的 `*.site.fde2e.com` 指回旧入口（若已切换）或保持 site.worker 404（无通道时）。
3. tunnel.worker 可继续运行；`GET /api/tunnels?all=true` 对账通道状态。
4. 如需彻底停用：吊销全部通道（hive UI 或 tunnel API），再停 tunnel-worker。
5. 已生成的用户 frpc 配置将登录失败（frps 停止）；用户侧无需泄露 token。

## 5. 独立 compose 栈（host 网络备选）

`docker-compose.frps.yml` 保留为「不并入 hive compose」时的独立栈（compose 项目
`fde2e-tunnel`、host 网络、vhost 真正绑 127.0.0.1）。注意它与 hive 栈的 site.worker 跨网络：
bridge 容器无法访问宿主回环 18080，需要 site.worker 侧 `extra_hosts: host.docker.internal:host-gateway`
（当前未加，故生产不用该形态）。

生产实际选择 bridge（并入 hive compose）的理由：

- vhost 完全不发布宿主，公网不可直连 18080（比 host 网络绑回环更小的暴露面）；
- site.worker / tunnel.worker / frps 同 compose 网络，服务名直连，无需 host-gateway；
- 控制口 13790 由 compose publish，SWAS 只放行该端口；
- 代价：frps 看到的 frpc 源地址是 docker 网关地址（非真实客户端 IP），当前审计不依赖该字段。

本地 E2E（`deploy/tunnel/e2e/`）用 bridge + `127.0.0.1` publish，是 macOS Docker Desktop
不支持 host 网络的测试形态。

## 6. 对账与排障

- 通道清单：`GET /api/tunnels?all=true`（hive，admin）或 `GET /api/channels?all=true`（tunnel）。
- 路由清单：site.worker `GET /api/routes?status=active`（服务签名，运维脚本）。
- frps 在线：`curl -fsS -u "$FRPS_ADMIN_USER:$FRPS_ADMIN_PASSWORD" http://127.0.0.1:17001/api/serverinfo`
- 典型故障：
  - frpc 登录 `token in login doesn't match` → frps 残留了 `auth.token`（必须为空）或 plugin 路径错误。
  - frpc 登录成功但访问 404 → site.worker 路由未注册/已吊销；查 `GET /api/routes?host=...`。
  - frps 报 plugin 连接失败 → tunnel.worker 未起/地址端口不对/plugin 路径 secret 不一致。
- 审计：hive `auth_events`（tunnel.channel.create/revoke）；tunnel `tunnel_events`
  （create/revoke/expire/reject/plugin.reject）；均无价格字段、无令牌明文。
