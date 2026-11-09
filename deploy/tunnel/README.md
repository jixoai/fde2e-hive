# deploy/tunnel — 生产 frps 数据面（官方通道）

> change `tunnel-worker-service`（S3 网络传输服务）。控制面是 `apps/tunnel-worker`；
> 本目录只放**生产 frps 容器/配置模板/上线手册**。生产执行归 S6（DNS/证书/防火墙/端口登记）。

## 1. 链路

```
https://<slug>-<username>.site.fde2e.com
  → OpenResty 443（*.site.fde2e.com 证书，S6）
  → site.worker 15440（Host 路由，target_kind='channel'）
  → http://127.0.0.1:18080（frps vhost，Host 透传）
  → frps 按 subdomain 找 proxy（frps server plugin 校验通道令牌）
  → 用户 frpc（TLS + 通道令牌 + metadatas）
  → <targetHost>:<targetPort>（用户本地服务）
```

与既有 dev frps（13600/13601）**完全隔离**：独立 compose 项目 `fde2e-tunnel`、独立容器、
独立 vhost 口；不读写 dev frps 的配置/进程。

## 2. 端口与登记（PORT.md 待办）

| 端口 | 用途 | 公网 | PORT.md |
|---|---|---|---|
| 13790/TCP | frps 控制口（frpc 登录） | 是（待防火墙放行） | **待登记（S6）** |
| 18080/TCP | frps vhost HTTP | 否（127.0.0.1） | 不登记（仅回环） |
| 17001/TCP | frps dashboard/healthz | 否（127.0.0.1） | 不登记（仅回环） |
| 15470/TCP | tunnel.worker + frps plugin | 否（127.0.0.1） | 不登记（仅回环） |

上线清单（S6）：

1. DNS：`*.site.fde2e.com` 泛解析指向边缘；证书走 DNS-01（境外 80/443 备案拦截约束，
   见 `deploy/site/certbot/README.md`）。
2. OpenResty：复用 `deploy/site/nginx/site.fde2e.com.conf`（`*.site.fde2e.com` → site.worker）。
3. 防火墙：仅放行 **13790/tcp**；18080/17001/15470 保持回环。
4. 生成 plugin 路径秘密：`FRPS_PLUGIN_SECRET=$(openssl rand -hex 24)`；
   两处（frps 的 `FRPS_PLUGIN_PATH` 与 tunnel.worker 的 `FRPS_PLUGIN_SECRET`）必须一致；
   只写部署环境/`.env`（600），禁止入仓库/日志。
5. `docker compose -f deploy/tunnel/docker-compose.frps.yml --env-file deploy/tunnel/.env up -d`。
6. 健康：`curl -fsS http://127.0.0.1:17001/healthz`；`docker logs fde2e-tunnel-frps` 看 plugin 注册。
7. tunnel.worker 环境：`FRPS_PLUGIN_SECRET` / `FRPS_VHOST_URL=http://127.0.0.1:18080`，
   `FRPS_PLUGIN_PATH=/frps/plugin/<FRPS_PLUGIN_SECRET>` 与 frps 配置一致。
8. 用 `deploy/tunnel/e2e/` 的本地 compose 先做链路验收，再上生产。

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
- `vhostHTTPPort` 只监听 `127.0.0.1`；`proxyBindAddr=127.0.0.1`。生产用 `network_mode: host`
  才能让回环绑定真实生效（bridge 模式需把 vhost 口 publish 到 127.0.0.1，并接受容器内
  `proxyBindAddr=0.0.0.0` 的差异；见 §5 备选）。
- `transport.tls.force = true`；frpc 模板 `transport.tls.enable = true`。
- `[[httpPlugins]] ops=["Login","NewProxy"]` 指向 tunnel.worker；plugin 不可达时 frps 登录失败
  （fail-closed），这是预期行为。

## 4. 回滚

1. `docker compose -f deploy/tunnel/docker-compose.frps.yml down`（不影响 dev frps）。
2. 把 OpenResty 的 `*.site.fde2e.com` 指回旧入口（若已切换）或保持 site.worker 404（无通道时）。
3. tunnel.worker 可继续运行；`GET /api/tunnels?all=true` 对账通道状态。
4. 如需彻底停用：吊销全部通道（hive UI 或 tunnel API），再停 tunnel.worker。
5. 已生成的用户 frpc 配置将登录失败（frps 停止）；用户侧无需泄露 token。

## 5. bridge 模式备选（不能使用 host 网络时）

- `frps.toml` 的 `FRPS_PROXY_BIND_ADDR` 设为 `0.0.0.0`（容器内），compose `ports` 只 publish
  `127.0.0.1:18080:8080`；这样宿主回环可达、公网仍不可直连。
- plugin `FRPS_PLUGIN_ADDR` 用 `host.docker.internal:15470`（compose `extra_hosts:
  host.docker.internal:host-gateway`），tunnel.worker 需监听 `0.0.0.0`（仅测试/受控内网）。
- 生产 Linux 优先 host 网络（vhost 真正只绑回环）。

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
