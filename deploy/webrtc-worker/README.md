# WebRTC 二期 · 公共 TURN 数据面 + 凭证控制面（webrtc-worker-service）

一期 `feat-webrtc-public-stun` 只有公共 STUN（3478，无 relay/无凭证）。本目录交付二期
（S4）的**公共 TURN 数据面**部署资产；凭证控制面代码在 `apps/webrtc-worker`（同仓库，
迁移 `db/migrations/0003_webrtc_worker.sql`）。

## 1. 拓扑与隔离

```
OpenResty 443
├─ webrtc.worker.fde2e.com ──► 127.0.0.1:15450 apps/webrtc-worker
│    /v1/turn-credentials、/v1/admin/*、/healthz
└─ webrtc.fde2e.com
     /v1/ice ──► worker（失败回退一期静态 STUN JSON）

媒体面（不经 OpenResty）：
  STUN 3478/udp ──► coturn-webrtc-stun（一期，--stun-only）
  TURN 3479/udp+tcp ──► coturn-webrtc-turn（本目录），relay 49310-49350/udp
```

| 实例 | 监听 | relay | 鉴权 | 归属 |
|---|---|---|---|---|
| `coturn-webrtc-stun` | 3478/udp+tcp | 无 | `--stun-only --no-auth` | 一期 |
| `coturn`（omni 内部） | 3480/udp+tcp | 49210-49250/udp | `use-auth-secret` | omni |
| `webrtc-turn`（本目录） | **3479/udp+tcp** | **49310-49350/udp** | `use-auth-secret` + worker 签发 | 本 change |

三者不共享 secret / 端口 / 进程 / 配额；启动/回滚本栈不影响 3478、3480。

## 2. 端口登记（先登记后占用）

**本 change 只列出待登记清单，正式落笔由主仓变更线完成**（`.agents/docs/PORT.md`
「段外例外（生产媒体面）」表追加）：

```md
| 3479 | TCP+UDP | webrtc-turn | fde2e-cloud（SWAS 云防火墙层放行） | 公共 TURN 监听（webrtc.fde2e.com；REST 临时凭证） | 待登记 | 2026-11-09 |
| 49310-49350 | UDP | webrtc-turn | fde2e-cloud（同上） | 公共 TURN relay 端口段（与 49210-49250 隔离） | 待登记 | 2026-11-09 |
```

- worker HTTP 域名（`webrtc.worker.fde2e.com`）按项目纪律**免登记**（HTTP 域名）。
- worker 本机监听 `127.0.0.1:15450`（回环内部口，非公网）。

## 3. 上线前置

### 3.1 DNS

- `webrtc.fde2e.com` 已有一期显式 A 记录（复用）。
- 新增 `webrtc.worker.fde2e.com` A → `${SERVER_IP}`（或改单级域名
  `webrtc-worker.fde2e.com`，见 §3.2 证书说明）。

### 3.2 证书（关键差异）

- `webrtc.worker.fde2e.com` 是**两级子域**，现有 `*.fde2e.com` 泛证书**不覆盖**。
  必须二选一：
  1. acme.sh DNS-01 签发精确证书 `webrtc.worker.fde2e.com`（或 `*.worker.fde2e.com`），
     放到 OpenResty 容器内 `/www/alpha/_ssl/webrtc.worker.fullchain.pem` / `.privkey.pem`；
  2. 改用单级 `webrtc-worker.fde2e.com`（复用泛证书）——需同步改 vhost `server_name`
     与调用方 `TURN_API_URL`。
- 证书未就绪的过渡期：用 `webrtc.fde2e.com/v1/turn-credentials`（vhost 已预留同 upstream
  location，鉴权不变），`/v1/ice` 仍可在 `webrtc.fde2e.com` 正常升级。

### 3.3 防火墙（阿里云 SWAS）

```bash
aliyun swas-open CreateFirewallRule --RegionId cn-shanghai \
  --InstanceId "${SWAS_INSTANCE_ID}" --RuleProtocol Udp --Port 3479 \
  --Remark "webrtc public TURN (webrtc-worker-service)"
aliyun swas-open CreateFirewallRule --RegionId cn-shanghai \
  --InstanceId "${SWAS_INSTANCE_ID}" --RuleProtocol Tcp --Port 3479 \
  --Remark "webrtc public TURN TCP fallback"
# relay 段：按控制台的端口范围规则放行 49310-49350/udp（或逐段/脚本循环）
```

### 3.4 Secrets

| 变量 | 用途 | 生成 |
|---|---|---|
| `TURN_SECRET` | coturn `--static-auth-secret` 与 worker 签发共用 | `openssl rand -base64 48` |
| `SERVICE_SECRET` | 服务间 HMAC 签名（hive/omni 与 worker 同值） | `openssl rand -base64 48` |

只存服务器 env 文件（600）：`/opt/fde2e/webrtc-worker/.env`（本栈）与
`/etc/fde2e/webrtc-worker.env`（worker 进程）。**禁止**入库/日志/文档明文。

## 4. 镜像

公共 TURN 复用 omni 的 coturn 镜像（含 Go `turn-healthcheck`）：

```bash
# 在 fde2e-omni-v1 仓根；生产 amd64 / 本地 arm64 二选一
docker buildx build --platform linux/amd64 --load \
  -f deploy/omni/Dockerfile.coturn -t fde2e/omni-coturn:latest deploy/omni

# 传到服务器（或服务器本地构建）
docker save fde2e/omni-coturn:latest | gzip -1 | ssh fde2e-cloud 'gunzip | sudo -n docker load'
```

## 5. 数据面部署（coturn）

```bash
rsync -az deploy/webrtc-worker fde2e-cloud:/opt/fde2e/webrtc-worker
ssh fde2e-cloud 'cd /opt/fde2e/webrtc-worker && cp .env.example .env && chmod 600 .env'
# 编辑 .env：TURN_SECRET / TURN_EXTERNAL_IP（服务器公网 IP）/ 额度
ssh fde2e-cloud 'cd /opt/fde2e/webrtc-worker && sudo docker compose up -d --no-build'
ssh fde2e-cloud 'cd /opt/fde2e/webrtc-worker && sudo docker compose ps'
ssh fde2e-cloud 'cd /opt/fde2e/webrtc-worker && sudo docker inspect -f "{{.State.Health.Status}}" webrtc-turn'
# → healthy（健康检查=真实 TURN Allocate + Refresh 释放）
```

## 6. 凭证控制面部署（worker）

### 6.1 systemd（推荐：与 hive 同机同库）

```bash
# 服务器上拉取/更新本仓（部署线决定检出路径，示例 /opt/fde2e/hive）
cd /opt/fde2e/hive && pnpm install --filter @fde2e-hive/webrtc-worker --prod
sudo install -m 600 -D /dev/null /etc/fde2e/webrtc-worker.env
# 编辑 /etc/fde2e/webrtc-worker.env：
#   DATABASE_URL=postgres://.../hive
#   SERVICE_SECRET=...
#   TURN_SECRET=...            # 与本目录 .env 同值
#   TURN_HOST=webrtc.fde2e.com
#   TURN_PORT=3479
#   TRUST_PROXY=true
#   PORT=15450 / HOST=127.0.0.1
sudo systemctl daemon-reload && sudo systemctl enable --now fde2e-webrtc-worker
```

unit 模板（`/etc/systemd/system/fde2e-webrtc-worker.service`）：

```ini
[Unit]
Description=FDE2E webrtc.worker (TURN credential control plane)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=fde2e
WorkingDirectory=/opt/fde2e/hive
EnvironmentFile=/etc/fde2e/webrtc-worker.env
ExecStart=/usr/bin/node apps/webrtc-worker/src/index.ts
Restart=always
RestartSec=3
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

首次部署先跑迁移（幂等；与 hive API 同链）：

```bash
cd /opt/fde2e/hive && pnpm db:migrate
```

### 6.2 容器（可选）

```bash
docker build -f deploy/webrtc-worker/Dockerfile.worker -t fde2e/webrtc-worker:latest .
docker run -d --name webrtc-worker --restart unless-stopped \
  -p 127.0.0.1:15450:15450 --env-file /etc/fde2e/webrtc-worker.env \
  fde2e/webrtc-worker:latest
```

> 镜像内置 `HOST=0.0.0.0`（容器内网卡）；宿主发布口用 `-p 127.0.0.1:15450:15450`
> 限制为本机回环，公网只经 OpenResty。若自建镜像，务必保留该 `HOST` 或显式 `-e HOST=0.0.0.0`。

注意容器访问 PostgreSQL 的主机地址（Linux 用 `--add-host=host.docker.internal:host-gateway`
或 host 网络）；`DATABASE_URL` 指向可达库。

## 7. OpenResty

```bash
CONF_DIR=/opt/1panel/apps/openresty/openresty/conf/conf.d
scp deploy/webrtc-worker/webrtc.worker.fde2e.com.conf fde2e-cloud:/tmp/
scp deploy/webrtc-worker/webrtc.fde2e.com.conf fde2e-cloud:/tmp/
ssh fde2e-cloud "sudo cp $CONF_DIR/webrtc.fde2e.com.conf $CONF_DIR/webrtc.fde2e.com.conf.bak-\$(date +%Y%m%d-%H%M%S) 2>/dev/null || true; \
  sudo install -m 0644 /tmp/webrtc.worker.fde2e.com.conf $CONF_DIR/; \
  sudo install -m 0644 /tmp/webrtc.fde2e.com.conf $CONF_DIR/; \
  sudo docker exec 1Panel-openresty-uerE nginx -t && \
  sudo docker exec 1Panel-openresty-uerE nginx -s reload"
```

容器名以实际 `docker ps` 为准。部署前确认证书文件已就位（§3.2）。

## 8. 验证（上线断言）

```bash
# 8.1 worker 健康（DB + coturn 探针）
curl -fsS https://webrtc.worker.fde2e.com/healthz | jq .
# → {"ok":true,"db":"ok","coturn":{"reachable":true,"rttMs":...}}

# 8.2 匿名 ICE：与一期逐字一致（仅 STUN）
curl -fsS https://webrtc.fde2e.com/v1/ice
# → {"iceServers":[{"urls":["stun:webrtc.fde2e.com:3478"]}]}

# 8.3 签名签发（SERVICE_SECRET 只从环境读）
SERVICE_SECRET=... node deploy/webrtc-worker/request-token.mjs \
  POST /v1/turn-credentials '{"account":"u_demo"}'
# 把输出的四个头带入 curl -H，POST 同一 body → 200（username/credential/iceServers/quota）
```

真实 TURN Allocate 断言（本地或跳板机）：

```bash
cd <fde2e-omni-v1>/deploy/omni/turn-healthcheck
STUN_ONLY=1 TURN_HOST=webrtc.fde2e.com TURN_PORT=3479 go run .   # STUN_ONLY PASS
TURN_HOST=webrtc.fde2e.com TURN_PORT=3479 TURN_SECRET=... go run .  # TURN Allocate PASS
```

## 9. 本地起验（开发机，不动线上）

```bash
# 镜像（本地 arm64）
cd <fde2e-omni-v1>
docker buildx build --platform linux/arm64 --load \
  -f deploy/omni/Dockerfile.coturn -t fde2e/omni-coturn:latest deploy/omni

# 数据面：宿主 34790 → 容器 3479；relay 段保持 49310-49350
cd <fde2e-hive>/deploy/webrtc-worker
TURN_SECRET="<local-test-secret>" TURN_EXTERNAL_IP=127.0.0.1 TURN_HOST_PORT=34790 \
  docker compose up -d --no-build

# 两档探针（Go）
cd <fde2e-omni-v1>/deploy/omni/turn-healthcheck
STUN_ONLY=1 TURN_HOST=127.0.0.1 TURN_PORT=34790 go run .
TURN_HOST=127.0.0.1 TURN_PORT=34790 TURN_SECRET="<local-test-secret>" go run .

# worker E2E：签发凭证 → Allocate → 断言 relay 端口在 49310-49350
cd <fde2e-hive>
E2E_TURN_HOST=127.0.0.1 E2E_TURN_PORT=34790 E2E_TURN_SECRET="<local-test-secret>" \
E2E_TURN_RELAY_MIN=49310 E2E_TURN_RELAY_MAX=49350 \
  pnpm --filter @fde2e-hive/webrtc-worker test
```

## 10. 回滚

```bash
# ① 摘 worker vhost（先备份）
ssh fde2e-cloud "sudo rm -f $CONF_DIR/webrtc.worker.fde2e.com.conf && \
  sudo docker exec 1Panel-openresty-uerE nginx -t && sudo docker exec 1Panel-openresty-uerE nginx -s reload"
# ② 恢复 webrtc.fde2e.com 一期 vhost（静态 /v1/ice；保留 3478 服务）
# ③ 停 worker：sudo systemctl stop fde2e-webrtc-worker（或 docker stop webrtc-worker）
# ④ 停 TURN：cd /opt/fde2e/webrtc-worker && sudo docker compose down
# ⑤ SWAS 删除 3479 / 49310-49350 规则；PORT.md 对应行改 released
```

不影响一期 STUN（3478）与 omni 内部 TURN（3480/49210-49250）及任何主栈容器。

## 11. 运维注意

- **时钟同步**：凭证 username 前缀是绝对过期时间，worker 与 coturn 必须 NTP 同步；
  偏移过大会导致凭证提前失效/被拒。
- **封禁只阻断新签发**：coturn REST 凭证在 TTL 内无法提前吊销；默认 TTL 1h 即最大窗口。
- **nonce 重放缓存为单进程内存**：worker 多实例部署前必须改为共享存储（本 change 单实例）。
- **密钥轮换**：轮换 `TURN_SECRET` 需同时改 coturn `.env` 与 worker env 并重启两侧；
  coturn 只持有新 secret，轮换后**存量凭证立即失效**（客户端重新取凭证即可）。
- worker 只绑回环；公网只经 OpenResty。`TRUST_PROXY=true` 仅在生产边缘设置。
