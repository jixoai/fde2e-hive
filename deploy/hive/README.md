# FDE2E Hive 生产部署（deploy/hive）

> **2026-11-11 起：生产为 Go 实现（`server/`）**
> - 镜像：`deploy/hive/Dockerfile.go`；栈：`docker-compose.go.yml`（pg + api + dataplane + frps，无 node/coturn）
> - 进程：`hive serve`（API）＋`hive-worker dataplane`（site + TURN + frps 插件）
> - 切换 runbook / 回滚：`openspec/changes/hive-go-rewrite/CUTOVER.md`；Node 实现已归档 `attic/hive-node/`
> - 下文 §0–§10 的服务名/构建方式为 Node 时代历史记录；端口（8804/8805/8807/3479/18080/13790）保持不变，属 drop-in

> 目标：把 hive 基础平台上线到 fde2e-cloud（阿里云轻量·上海，2C4G）。
> 组件：PostgreSQL 17 + hive API（含 auth worker 面） + hive Web(SPA) + site.worker + webrtc.worker + tunnel.worker + 公共 TURN(coturn) + 生产 frps（官方通道）。
> 纪律：只新增容器/回环端口/vhost；不触碰 omni/skills/console/relay/mgmt/bugsink 与 1Panel/frps。

## 管理员登录（Owner 快速入口）

> 2026-12-29 起：统一登录中心迁入独立账号域（change `hive-account-domains`）；
> 2026-12-30 起主域更名 `account.fde2e.com`（change `rename-accounts-host`，旧域仅 302 重定向）。
> `hive.fde2e.com` 是内部管理端。未登录访问 hive 页面时由 SPA 渲染 Hive 登录页
> （品牌 Hive 管理端 +「使用 FDE2E 账户登录」入口 → `https://account.fde2e.com` 登录 →
> 一次性 `sso_code` 回跳换取 hive host-only 管理会话）；nginx 不再对页面请求做 302，
> hive 不接受密码/通行密钥直登（`/api/auth/login` 等 404），旧 OIDC 端点已移除。

- 登录地址：<https://hive.fde2e.com/> 未登录会进入 Hive 登录页，点「使用 FDE2E 账户登录」
  跳转统一登录中心；也可直接打开
  <https://account.fde2e.com/login?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F>
  （登录页标题「登录 FDE2E」；internal 员工与 external 客户共用同一表单）
- 默认用户名：`hiveowner`（由 env 的 `HIVE_ADMIN_USERNAME` 决定）
- 密码：本地 `fde2e-hive-v0/.env` 的 `HIVE_ADMIN_PASSWORD`（脚本/日志不回显值）
- 快速查看：在仓库根执行 `pnpm hive:login`（输出 account 登录 URL、用户名、密码键名，
  不打印密码）
- 校验配置：`pnpm hive:env-check`（输出脱敏摘要；必需键缺失/格式错误时退出非零）
- 同步/重置：`bash deploy/hive/deploy-go.sh` 部署时幂等执行 `hive admin set-password`，
  按 env 创建/提升/重置管理员（账号 MUST 满足 `realm='internal'`、`actor_kind='human'`、
  `role='admin'`）并写审计；改密码 = 修改本地 env 的 `HIVE_ADMIN_PASSWORD`
  后重新部署。admin-sync **无条件执行**（先落 PG 侧管理员建号/提升/重置）；若 Stalwart
  尚未就绪，只会让附带的邮箱密码同步 Warn 跳过，不影响 Hive 管理员账号/新密码。
- 管理员 env 是唯一来源：服务器 `/opt/fde2e/hive/.env` 由部署脚本生成（旧文件备份为
  `.env.pre-deploy.<stamp>`，0600），不要直接编辑服务器文件。
- `deploy/hive/sync-admin.sh` 管理员凭据对齐脚本同样强制 `realm='internal'`、
  `actor_kind='human'`、`role='admin'`；已存在账号 `realm != internal`（或
  `actor_kind != human`）时拒绝提升/同步并报错，日志/命令均不打印密码。

## 0. 拓扑

```
Internet
 ├─ https://account.fde2e.com       → OpenResty 443（统一登录中心与用户端，主 vhost）
 │    ├─ /        SPA dist（/www/hive/web，按 host 渲染 accounts 壳层）
 │    ├─ /api/    → 127.0.0.1:8804  fde2e-hive-api（/api/admin/* 不代理，404）
 │    ├─ /.well-known/*、/oauth/* → 127.0.0.1:8804（OIDC issuer 协议端点）
 │    ├─ /oauth/authorize/consent、/cli/authorize → SPA 页面
 │    └─ POST /api/cli/token → 127.0.0.1:8804（CLI 换票）
 ├─ https://accounts.fde2e.com      → 302 https://account.fde2e.com<同 path+query>（旧域纯重定向，
 │                                    无 API/会话/cookie；nginx/accounts.fde2e.com.conf）
 ├─ https://hive.fde2e.com          → OpenResty 443（内部管理端）
 │    ├─ /        SPA dist（含 /login：未登录渲染 Hive 登录页 +「使用 FDE2E 账户登录」入口；nginx 不 302）
 │    ├─ /api/    → 127.0.0.1:8804  fde2e-hive-api（未登录 401，不做 302）
 │    └─ /.well-known/*、/oauth/*、/cli/authorize → 410；/api/auth/login 等 → 404
 ├─ https://site.worker.fde2e.com   → 127.0.0.1:8805  fde2e-hive-site-worker
 ├─ https://<label>.site.fde2e.com  → 127.0.0.1:8805（Host 透传，site_routes 反向代理）
 │    └─ target_kind=channel → http://frps:18080（compose 网络，不发布宿主）
 │         → frps → 用户 frpc（TLS + 每通道令牌）→ 用户本地服务
 ├─ https://webrtc.worker.fde2e.com → 127.0.0.1:8806  fde2e-hive-webrtc-worker
 ├─ https://tunnel.worker.fde2e.com → 127.0.0.1:8807/healthz（仅健康检查；管理/插件接口不公网）
 ├─ https://auth.worker.fde2e.com   → 127.0.0.1:8804/v1/*（服务令牌核验：/v1/healthz + /v1/introspect；
 │                                      引擎内嵌 hive，不抽容器；/api/* 与 SPA 不在该域暴露）
 ├─ https://webrtc.fde2e.com        → /v1/ice、/v1/turn-credentials → 8806（失败回退静态 STUN）
 ├─ https://mail.fde2e.com          → 302 https://hive.fde2e.com/mail（Hive 第一方 Webmail）
 ├─ https://pay.fde2e.com          → 127.0.0.1:8810（Hive pay 网关，白名单协议面）
 ├─ MX fde2e.com → mail.fde2e.com:25 → fde2e-hive-stalwart（465/587/993 同容器）
 ├─ tunnel.fde2e.com:13790/tcp      → fde2e-hive-frps 控制口（frpc 登录；TLS 强制）
 └─ TURN 3479/tcp+udp，relay 49310-49510/udp → fde2e-hive-turn（coturn，use-auth-secret）
```

容器与端口（全部只发布到宿主回环，TURN 与 frps 控制口除外）：

| 容器 | 镜像 | 宿主端口 | mem_limit |
|---|---|---|---|
| `fde2e-hive-pg` | postgres:17-alpine | 127.0.0.1:5433 | 128m |
| `fde2e-hive-api` | fde2e/hive-api:<tag> | 127.0.0.1:8804 | 192m |
| `fde2e-hive-site-worker` | fde2e/hive-site-worker:<tag> | 127.0.0.1:8805 | 96m |
| `fde2e-hive-webrtc-worker` | fde2e/hive-webrtc-worker:<tag> | 127.0.0.1:8806 | 96m |
| `fde2e-hive-tunnel-worker` | fde2e/hive-tunnel-worker:<tag> | 127.0.0.1:8807 | 96m |
| `fde2e-hive-frps` | fatedier/frps:v0.62.1 | 0.0.0.0:13790（控制口）；127.0.0.1:17001（dashboard） | 64m |
| `fde2e-hive-turn` | fde2e/omni-coturn:latest | 3479/tcp+udp，49310-49510/udp | 96m |
| `fde2e-hive-stalwart` | stalwartlabs/stalwart:v1.2.2-alpine | 25/465/587/993/tcp（公网）；127.0.0.1:8809（JMAP admin；容器侧仅 mail-net） | 160m |
| `fde2e-hive-pay` | fde2e/hive:<tag>（`serve pay`） | 127.0.0.1:8810（pay 网关，仅 OpenResty 白名单 vhost 反代） | 64m |

工作邮箱的部署/初始化/备份/排障见 [`mail/README.md`](mail/README.md)；25/465/587/993 为主仓
`PORT.md` 已登记的段外例外。

### 0.1 邮件网络隔离（Go 栈当前实现，2026-12-04）

`docker-compose.go.yml` 定义两个网络，Stalwart 管理面与业务/数据面隔离：

| 网络 | 成员 | 说明 |
|---|---|---|
| `fde2e-hive_default` | pg、api、dataplane、frps（+ 运行中的 admin-sync） | 业务/数据面；**不包含 stalwart**，dataplane/frps 无法解析或访问邮件管理面 |
| `fde2e-hive_mail-net` | stalwart、api、admin-sync | 独立 bridge（**非** `internal`）；邮件控制面专用，Stalwart 仍可经宿主 NAT 出站 relay |

- Stalwart 只加入 `mail-net`：25/465/587/993 为公网邮件端口，8080 只发布
  `127.0.0.1:${HIVE_MAIL_ADMIN_PORT:-8809}`，不监听 0.0.0.0；容器间仅 api/admin-sync
  经 `mail-net` 访问 `http://stalwart:8080`。
- `mail-net` **不能设为 `internal: true`**：Stalwart 需要出站到 `smtp.resend.com:465` 等公网中继。
- SnappyMail 已于 2026-12-03 永久下线，生产数据是否保留尚未核实；`mail.fde2e.com`
  仅 302 到 Hive 第一方 Webmail。
- `pg`/`api`/`stalwart`/`admin-sync` 增加 `cap_drop: [NET_RAW]`；Stalwart 保留
  `NET_BIND_SERVICE`，仍可绑定 25/465/587/993。

验证（服务器本机；`docker compose` 项目名为 `fde2e-hive`）：

```bash
# 8809 只能出现在 127.0.0.1，不应出现 0.0.0.0
sudo ss -lntp | grep ':8809'
# stalwart 只应在 mail-net；default 网络成员中不应出现 stalwart
sudo docker network inspect fde2e-hive_mail-net \
  --format '{{range .Containers}}{{.Name}} {{end}}'
sudo docker network inspect fde2e-hive_default \
  --format '{{range .Containers}}{{.Name}} {{end}}'
sudo docker inspect fde2e-hive-stalwart \
  --format '{{range $n, $v := .NetworkSettings.Networks}}{{$n}} {{end}}'
# 管理面本机可达（200）
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8809/healthz/live

# 反向验证：先确认 frps 在运行，再断言 default 网络解析不到 stalwart。
# 只把 DNS 失败（bad address）当预期；其他错误必须暴露。
[ "$(sudo docker inspect -f '{{.State.Running}}' fde2e-hive-frps)" = "true" ] \
  || { echo "frps container is not running"; exit 1; }
if out=$(sudo docker exec fde2e-hive-frps \
  wget -q -O- --timeout=3 http://stalwart:8080/healthz/live 2>&1); then
  echo "UNEXPECTED: frps reached stalwart"; exit 1
fi
case "$out" in
  *"bad address"*) echo "expected: stalwart not resolvable from default network" ;;
  *) echo "UNEXPECTED: non-DNS failure: $out"; exit 1 ;;
esac
```

frps vhost（18080）**不发布宿主**：只在 compose 网络内由 site.worker 访问（`http://frps:18080`）。

TCP 隧道（Wave 1b，2026-11-14 生产启用）：frps `allowPorts` 为 **20000–20999/tcp**，接口只在
该段分配 `remote_port`。宿主入口**不用 docker 逐端口 publish**——1201 个端口会让
userland-proxy 起上千进程，把小内存 SWAS 打满（2026-11-14 实证：0 内存 / load 29）；
改为 **iptables DNAT 直转 frps 容器 IP**，由 `deploy-go.sh` 在每次部署后幂等重装
（recreate 后容器 IP 变化会先清旧规则再装新规则）：

```
iptables -t nat -A PREROUTING -p tcp --dport 20000:20999 -j DNAT --to-destination <frps容器IP>
iptables -A FORWARD -p tcp -d <frps容器IP> --dport 20000:20999 -j ACCEPT
```

规则不随重启保留，且 frps recreate 后容器 IP 会变——由 oneshot systemd unit 自愈：

- `deploy/hive/tcp-dnat.sh`（单一实现，安装到 `/opt/fde2e/hive/bin/tcp-dnat.sh`）
- `deploy/hive/fde2e-hive-tcp-dnat.service`（`After=docker.service`，开机跑一次，幂等；
  `systemctl status fde2e-hive-tcp-dnat` 可查，失败退出非 0）
- `deploy-go.sh` 每次部署都会同步脚本/unit 并 `systemctl restart`，因此 recreate 后自动指向新 IP

手工恢复：`sudo systemctl restart fde2e-hive-tcp-dnat`。`TUNNEL_TCP_ENABLED=true` 只有在
DNAT 规则在位时才开启，否则用户会创建出连不通的隧道。

宿主目录：

```
/opt/fde2e/hive/
├─ .env                 600  root（密钥；deploy.sh 首建生成，绝不覆盖）
├─ secrets/             700  root
│   ├─ admin-initial    600（ADMIN_USERNAME / ADMIN_PASSWORD / ADMIN_DISPLAY_NAME）
│   └─ owner-invite     600（S6 验收后留下的 Owner 邀请码）
├─ pgdata/              700  uid/gid 70（postgres 容器）
├─ web/                 755  SPA dist（OpenResty /www/hive/web）
└─ src/                 755  源码检出（compose 构建上下文）
```

## 1. 首次部署

```bash
# 在仓库根（本工作树）执行；读取主仓 .env.team 的 SERVER_SSH_ALIAS / SERVER_IP
bash deploy/hive/deploy.sh
```

可选前置（推荐）：先在本机用初始化向导生成初版 env 与 admin 凭据，人工复核后再部署——

```bash
pnpm init:env --server   # 产出 deploy/hive/.env.generated（0600）与 deploy/hive/secrets/admin-initial（0600）
# 复核后用编辑器查看（值不回显），上传（600 root）：
#   deploy/hive/.env.generated        → /opt/fde2e/hive/.env
#   deploy/hive/secrets/admin-initial → /opt/fde2e/hive/secrets/admin-initial
# 再跑 bash deploy/hive/deploy.sh
```

与 deploy.sh 的关系：脚本对**已存在**的 `/opt/fde2e/hive/.env` 与 `secrets/admin-initial`
一律复用、不覆盖（首建时才随机生成密钥/凭据）。因此先跑 init-env 并上传后，deploy.sh 的
首建随机生成不再触发——两条路径等价（向导多一层人工复核与本地留档），选其一即可。

脚本语义（幂等）：

1. 建目录、首建 `/opt/fde2e/hive/.env`（600，随机密钥）与 `secrets/admin-initial`（600）；
2. 本地 `pnpm --filter @fde2e-hive/web build` 产出静态 dist；
3. tar-over-ssh 上传源码与 dist（服务器无 rsync）；
4. 服务器原生 amd64 `docker compose build`（node:24-bookworm-slim；可传 `NPM_REGISTRY`）；
5. 起 PG → 跑 `0001-0004`、site-worker 路由表与 tunnel 通道表迁移 → 起全栈 → 容器健康断言；
6. bootstrap admin（`node --env-file=/run/secrets/admin-initial`，凭据不进 argv）；
7. `curl 127.0.0.1:8804/8805/8806/healthz` 断言。

选项：`--skip-web`（复用 `apps/web/dist`）、`--skip-images`（只同步源码/产物并重启）。

手工分步（等价）：

```bash
sudo docker compose --env-file /opt/fde2e/hive/.env \
  -f /opt/fde2e/hive/src/deploy/hive/docker-compose.yml build
sudo docker compose ... up -d pg
sudo docker compose ... run --rm -T --no-deps api node apps/api/src/cli/migrate.ts </dev/null
sudo docker compose ... run --rm -T --no-deps site-worker node apps/site-worker/src/cli/migrate.ts </dev/null
sudo docker compose ... up -d
sudo docker compose ... run --rm -T --no-deps \
  -v /opt/fde2e/hive/secrets:/run/secrets:ro \
  api node --env-file=/run/secrets/admin-initial apps/api/src/cli/bootstrap-admin.ts </dev/null
```

## 2. 环境变量（单一来源：本地 fde2e-hive-v0/.env，600）

字段与生成方式见 `env.example`。本地唯一手写来源为工作区 `../../fde2e-hive-v0/.env`；
`deploy-go.sh` 按 `HIVE_ENV_FILE`（或 `--env-file`）→ 工作区 `../../fde2e-hive-v0/.env`
→ 子仓 `.env` 的顺序解析，部署前用 `scripts/hive-env-check` 校验必需键/格式（只输出
脱敏摘要），把同一份 env 以 0600 投递到服务器 `/opt/fde2e/hive/.env`；旧文件备份为
`/opt/fde2e/hive/.env.pre-deploy.<stamp>`（0600），启动/健康检查失败自动恢复。要点：

- 管理员登录：`HIVE_ADMIN_USERNAME` / `HIVE_ADMIN_PASSWORD` / `HIVE_ADMIN_DISPLAY_NAME`
  由部署幂等同步到数据库（`hive admin set-password`，写审计）；`HIVE_ADMIN_EMAIL` 为
  联系邮箱，`MAIL_SYSTEM_FROM` 为系统邮件发件人。`pnpm hive:login` 只输出用户名与
  密码键名，不打印密码值。登录入口见文首「管理员登录」。
- `POSTGRES_PASSWORD`、`BETTER_AUTH_SECRET`、`SERVICE_SECRET`、`TURN_SECRET` 首次部署随机生成；
  `SERVICE_SECRET` 必须 api/site-worker/webrtc-worker 同值（auth worker 面同样用它验签服务请求）；
  `TURN_SECRET` 必须 coturn/worker 同值。
- `TURN_EXTERNAL_IP` = 服务器公网 IP（NAT 后不给则 relay 地址不可达）。
- **TURN 限制模型＝只限带宽**（2026-11-12 裁决）：`accounts.turn_bandwidth_kbps` 预留＋共享令牌桶是唯一限制，
  签发凭证不限次数、并发 allocation 不限个数。`TURN_USER_QUOTA` / `TURN_DEFAULT_CONCURRENT_LIMIT`
  已废弃——旧 `.env` 保留这些键不会报错，也不再生效。
- `HIVE_IMAGE_TAG` 由 `deploy-go.sh` 以进程环境注入（不写入本地 env）；回滚镜像时用
  `HIVE_TAG=<上一 tag> bash deploy/hive/deploy-go.sh --skip-web`。
- `TRUST_PROXY=true` 仅在「只经 OpenResty 暴露」前提成立（本栈端口全部绑回环）。
- `SITE_WORKER_BASE_URL=http://site-worker:8805`（容器网络，不是 127.0.0.1）。
- `DB_POOL_MAX=10 / DB_INVITE_POOL_MAX=2 / REGISTRATION_CONCURRENCY=3`：2C4G 单实例连接预算。
- 官方通道（S6b）：`TUNNEL_SERVICE_SECRET`（api↔tunnel.worker HMAC）、`FRPS_PLUGIN_SECRET`
  （frps plugin 路径段，与 tunnel.worker 同值）、`FRPS_ADMIN_PASSWORD`（dashboard 仅回环）、
  `HIVE_TUNNEL_PORT=8807`、`TUNNEL_FRPS_SERVER_ADDR=tunnel.fde2e.com`、`TUNNEL_FRPS_SERVER_PORT=13790`。
  deploy.sh 对既有 `.env` 幂等补全这些键（已存在不改）；密钥只在服务器生成。
- 公共 TURN 自助凭证（S6c）：api 容器以 `WEBRTC_WORKER_BASE_URL=http://webrtc-worker:8806`
  （容器网络）调用 webrtc-worker，复用既有 `SERVICE_SECRET`（与 webrtc-worker 同值，env 已存在）；
  浏览器只访问 `GET /api/webrtc/ice`（登录态），`TURN_SECRET` 永不进入 api 容器。
  **上线待办**：重建 api 镜像（新 tag）→ `docker compose ... up -d api` → 登录态冒烟
  `/api/webrtc/ice`；缺 `SERVICE_SECRET` 时接口按 503 明确失败并启动告警。
- 双域与统一登录中心（change `hive-account-domains`；change `rename-accounts-host` 主域改
  `account.fde2e.com`）：`ACCOUNTS_ORIGIN=https://account.fde2e.com`、
  `HIVE_ORIGIN=https://hive.fde2e.com`、`OIDC_ISSUER=https://account.fde2e.com`（默认值已切
  account；Alpha 零兼容一次性切换，不长期保留旧 issuer）。`OIDC_ISSUER` MUST 等于
  `ACCOUNTS_ORIGIN`（`pnpm hive:env-check` 校验）；Passkey RP 默认由 `OIDC_ISSUER` 派生
  （`account.fde2e.com`），显式 `WEBAUTHN_RP_ID/RP_ORIGINS` 也 MUST 指向 account 域。
  `BETTER_AUTH_URL` 指向 account 域、`BETTER_AUTH_ALLOWED_HOSTS`/`WEB_ORIGINS` 同时含
  account 与 hive 两域。旧域 `accounts.fde2e.com` 仅 nginx 纯 302 重定向，不代理 API/不写 cookie。
- 注册策略与邮箱开关：internal 员工仅管理员代开 + internal 邀请核销（不可公网自助注册）；
  external 客户注册策略（`open|invite|closed`）由管理端 `settings`（`auth.registration_mode`）
  经 `PUT /api/admin/settings/auth` 配置，env 只留占位说明。`MAIL_AUTO_PROVISION` 仅控制
  reconciler 为 `realm='internal'` 活跃账号补建邮箱（external 永不自动开通/不获工作邮箱）；
  邮箱密码为每邮箱独立 app password，不跟随 FDE2E 密码。
- 应用 BFF（Bugsink / Skills 上游）：在生产 `/opt/fde2e/hive/.env` 配 `BUGSINK_URL`/`BUGSINK_TOKEN`/
  `BUGSINK_WEBHOOK_SECRET`、`SKILLS_PUBLIC_URL`/`SKILLS_ADMIN_URL`/`SKILLS_BFF_USER`/`SKILLS_BFF_PASS`/
  `SKILLS_ADMIN_USER`/`SKILLS_ADMIN_PASS`（compose 全部 `${KEY:-}` 可选，缺失只让对应路由 503，
  不影响 Hive 启动）；改完必须 `docker compose ... up -d api` 重建 api 容器才生效。
- **测试夹具（Shift-Left；change `feat-test-fixture-harness`）**：`TEST_FIXTURES_ENABLED`（默认
  `false`）、`TEST_FIXTURES_ALLOW_PRODUCTION`（默认 `false`）、`TEST_FIXTURES_TTL_MINUTES`
  （默认 60，范围 5–1440）、可选 `TEST_FIXTURES_JANITOR_INTERVAL_SECONDS`（默认 60，范围 5–86400）。
  关闭时 `/api/admin/test-fixtures/*` 一律 404 `E_NOT_FOUND`（不暴露管理面）。**⚠️ 强烈警告**：
  `HIVE_ENV=production` 下启用夹具仅限**有意为之的验收运行**，必须同时显式设置
  `TEST_FIXTURES_ALLOW_PRODUCTION=true`（否则 `Config.ValidateForServe` 直接报错、容器 fail-closed
  拒绝启动），并且必须走专用自动清理流程（`autoCleanup:true` + 合理 TTL 由 janitor 自动清理，或
  验收结束显式 `DELETE /api/admin/test-fixtures/runs/{id}` 并核对清理输出）。日常 E2E/调试优先使用
  独立测试库或本地环境，不要把生产库当测试场。清理是两阶段的：先软删邮箱并入队 `mail_jobs('delete')`，
  邮件 reconciler 确认销毁 Stalwart 引擎账号后才删除账号，未确认前清理返回 409 可重试、run 保持
  `cleaning`。场景 schema、ops 与迁移指引见 `qa/test-fixtures/README.md`。

### 2.1 应用中心（center.fde2e.com；change `feat-hive-center-management`）

控制台「应用中心」页（`/apps/center`）是 center.fde2e.com 的 Hive 管理面：读取中心静态
站点、登记/编辑应用公开信息与图标母图，并把增量静态包写入中心静态根。两个 env 键：

| 键 | 默认 | 作用 |
|---|---|---|
| `CENTER_ORIGIN` | `https://center.fde2e.com` | 管理面读取中心静态站点的 origin（只填 scheme+host，非 development 必须 https；`scripts/hive-env-check` 校验）。留空时管理页 503 `E_APP_NOT_CONFIGURED`。 |
| `CENTER_PUBLISH_DIR` | （空） | 中心静态根的**已存在可写绝对路径目录**（compose 内建议挂 `/opt/fde2e/hive/center:/var/lib/hive/center`，然后 `CENTER_PUBLISH_DIR=/var/lib/hive/center`）。未配置/目录不存在/不可写时管理页仍可登记，列表 `publishConfigured:false`，发布返回 503 `E_CENTER_PUBLISH_UNCONFIGURED`（界面显示只读提示）。 |

- **发布目录布局**（全部增量，不删除既有文件）：`api/v1/app-public/<key>.json` +
  `index.json`（重建自目录扫描）；`icons/<key>/<size>.png`（名称路由，nginx no-cache）、
  `icons/<sha256>/<size>.png`（内容寻址，immutable）、`icons/index.json`（与既有 CI 条目
  合并；既有 index 损坏时 fail-closed 拒绝覆盖）。
- **CI 生成的图标不可覆盖**：中心 CI 从主仓 `apps-catalog` 生成图标并写入
  `icons/index.json`（无 `namespace` 字段）。Hive 派生图标是独立命名空间
  `hive-local-v1`（Go 盒式降采样 + Go PNG 编码 ≠ CI sips 字节），只允许写/覆盖带该
  namespace 的条目；对 CI 图标 key 发布返回 409 `E_CENTER_ICON_OWNED_BY_CI`，需改主仓
  `apps-catalog/icons/<key>/master.png` 并重跑 `gen-api`。
- **持久化边界**：Hive 只写增量包到 `CENTER_PUBLISH_DIR`；该目录须由运维挂载/同步进中心
  静态根（`/www/center`，中心 nginx `/api/` 与 `/icons/` 直出）才能上公网，本仓库的
  `deploy-go.sh` 不负责中心同步。**注意**：主仓 apps-catalog 的 CI 生成是「整份重写」
  `icons/index.json` 与 `api/v1/manifest`；Hive 增量条目若要长期保留，须把对应应用并入
  主仓 catalog（Hive 对 CI 拥有的图标 key 会 409 拒绝，不能靠覆盖绕过）。未配置发布目录
  的部署是只读模式：只做登记，不发布。
- **图标输入限制**：`POST /api/admin/center/icons/{key}` 接受非隔行 8-bit PNG 母图，正方形
  512..1536 px，≤8 MiB，60 秒读超时；16-bit 与隔行 PNG 返回 400（提示导出 8-bit）。管线
  单并发（429 `E_RATE_LIMITED` + `Retry-After: 1`），每管理员 20 次/分（burst 10）；后台上传
  与发布共用容量 1 门禁。内存峰值由 48 MiB api 容器预算约束：上传体落临时文件（页缓存）、
  publish 以 1 MiB SQL 分块流式读母图并逐档编码直写文件，同进程「上传→立即发布」在 48m
  容器实测 `memory.events max/oom=0`（`memory.peak` ~38–42 MB）。详见 `server/docs/contract.md` §5.3。
- 上线增量：新增 pg 迁移 0060（`center_apps` / `center_icons`）；可选挂载发布目录 + 配
  `CENTER_PUBLISH_DIR`；重建 api 镜像（新源码）。未配 `CENTER_PUBLISH_DIR` 也可先上只读
  登记模式。

## 3. DNS

- `hive.fde2e.com`、`site.fde2e.com`、`webrtc.worker.fde2e.com`、`auth.worker.fde2e.com`
  由既有 `* A` 泛解析覆盖。
- `*.site.fde2e.com` 与 `*.worker.fde2e.com` 的泛解析已实测（`dig @223.5.5.5` 多级均返回边缘 IP）。
- 注意：TLS 通配证书只覆盖**一级**子域；租户域名形态固定 `<service>-<username>.site.fde2e.com`。

## 4. OpenResty vhost 与证书

vhost 模板在本目录 `nginx/`（目标：服务器 `${OPENRESTY_CONF_DIR}`，通常是
`/opt/1panel/apps/openresty/openresty/conf/conf.d/`）：

| 模板 | 目标文件 | 证书 |
|---|---|---|
| `hive.fde2e.com.conf` | `conf.d/hive.fde2e.com.conf` | `*.fde2e.com` → `/www/alpha/_ssl/` |
| `account.fde2e.com.conf` | `conf.d/account.fde2e.com.conf` | `*.fde2e.com` → `/www/alpha/_ssl/`（复用泛证书，无新增 cert 文件；统一登录中心主 vhost） |
| `accounts.fde2e.com.conf` | `conf.d/accounts.fde2e.com.conf` | `*.fde2e.com` → `/www/alpha/_ssl/`（旧域纯 302 → `account.fde2e.com`，无 API/cookie；复用泛证书） |
| `site.fde2e.com.conf` | `conf.d/site.fde2e.com.conf` | `*.site.fde2e.com` → `/www/site/_ssl/`（新签） |
| `site.worker.fde2e.com.conf` | `conf.d/site.worker.fde2e.com.conf` | `*.worker.fde2e.com` → `/www/worker/_ssl/`（已存在） |
| `webrtc.worker.fde2e.com.conf` | `conf.d/webrtc.worker.fde2e.com.conf` | `*.worker.fde2e.com` → `/www/worker/_ssl/`（已存在） |
| `tunnel.worker.fde2e.com.conf` | `conf.d/tunnel.worker.fde2e.com.conf` | `*.worker.fde2e.com` → `/www/worker/_ssl/`（已存在） |
| `auth.worker.fde2e.com.conf` | `conf.d/auth.worker.fde2e.com.conf` | `*.worker.fde2e.com` → `/www/worker/_ssl/`（已存在） |
| `webrtc.fde2e.com.conf` | `conf.d/webrtc.fde2e.com.conf`（覆盖既有，先备份） | `*.fde2e.com` |
| `pay.fde2e.com.conf` | `conf.d/pay.fde2e.com.conf`（首次创建为人工动作） | `*.fde2e.com` → `/www/alpha/_ssl/` |

证书签发（acme.sh DNS-01；服务器 `/root/.acme.sh`，Ali 凭据已存 account.conf）：

```bash
sudo /root/.acme.sh/acme.sh --issue --dns dns_ali -d '*.site.fde2e.com' --keylength ec-256
sudo install -d -m 700 /opt/1panel/apps/openresty/openresty/www/site/_ssl
sudo /root/.acme.sh/acme.sh --install-cert -d '*.site.fde2e.com' --ecc \
  --key-file       /opt/1panel/apps/openresty/openresty/www/site/_ssl/privkey.pem \
  --fullchain-file /opt/1panel/apps/openresty/openresty/www/site/_ssl/fullchain.pem \
  --reloadcmd      'docker exec 1Panel-openresty-uerE nginx -s reload'
```

落地与 reload（先 -t 后 reload；改动前备份既有同名文件；`nginx/*.conf` 一次装全部模板，
含 `auth.worker.fde2e.com.conf`）：

```bash
sudo cp conf.d/webrtc.fde2e.com.conf conf.d/webrtc.fde2e.com.conf.bak-$(date +%Y%m%d-%H%M%S)
# auth.worker（首次安装无同名文件则跳过；已存在先备份）
[ -f conf.d/auth.worker.fde2e.com.conf ] && \
  sudo cp conf.d/auth.worker.fde2e.com.conf conf.d/auth.worker.fde2e.com.conf.bak-$(date +%Y%m%d-%H%M%S)
sudo install -m 644 nginx/*.conf /opt/1panel/apps/openresty/openresty/conf/conf.d/
sudo docker exec 1Panel-openresty-uerE nginx -t && sudo docker exec 1Panel-openresty-uerE nginx -s reload
```

静态根：`/opt/1panel/apps/openresty/openresty/www/hive/web`（容器 `/www/hive/web`）。deploy.sh
在替换 `/opt/fde2e/hive/web` 后会自动同步到该静态根（cp + 原子目录交换）。

### 4.1 account.fde2e.com vhost（change `hive-account-domains`，2026-12-29；`rename-accounts-host` 更名，2026-12-30）

`nginx/account.fde2e.com.conf` 是统一登录中心与用户端入口（旧域 `accounts.fde2e.com` 仅由
`nginx/accounts.fde2e.com.conf` 做纯 302 重定向，不代理 API/不写 cookie），与 hive vhost 共用同一 API
进程（`127.0.0.1:8804`）与同一静态根 `/www/hive/web`，但会话 Cookie 各自 host-only
（`Path=/`、`Secure`、`HttpOnly`、`SameSite=Lax`，不设 `Domain=.fde2e.com`；nginx 不改写
Set-Cookie）。

路由规则：

| 路径 | 行为 |
|---|---|
| `/.well-known/openid-configuration`、`/.well-known/jwks.json` | 直达 API（OIDC issuer `https://account.fde2e.com`；JWKS 缓存 300s） |
| 其它 `/.well-known/*` | 404（不落 SPA） |
| `/oauth/authorize/consent` | SPA 页面（no-cache，try_files 回退 index.html） |
| 其它 `/oauth/*` | 直达 API 协议端点（authorize/token/userinfo/revoke/introspect/logout） |
| `/cli/authorize` | SPA 页面（CLI 浏览器授权） |
| `POST /api/cli/token` | 直达 API（no-store；Cookie/Set-Cookie 原样透传） |
| `/api/admin`、`/api/admin/*` | 404（accounts 域不代理管理 API，按 design §3） |
| `/api/token-api/ws` | 直达 API，WebSocket Upgrade/Connection 透传（本 conf 自有的 `$accounts_connection_upgrade` map） |
| `/api/mail/webmail/events` | 直达 API，SSE 长连接（`proxy_buffering off`，read timeout 3600s） |
| `/api/*` | 直达 API（`Host`/`X-Forwarded-*` 透传；保留 Origin/CORS 头由 API 处理） |
| `/` | SPA 回退（try_files index.html，no-cache） |

证书与上线说明：

- 证书复用 `*.fde2e.com` 泛证书（`/www/alpha/_ssl/fullchain.pem`、`privkey.pem`；acme.sh
  DNS-01 续期 reloadcmd 已挂）。无需新签证书；若改用专用证书，只替换本 conf 的两行
  `ssl_certificate*` 并 `nginx -t && nginx -s reload`。
- `deploy-go.sh` 已把 `nginx/account.fde2e.com.conf` 与 `nginx/accounts.fde2e.com.conf` 随发布
  资产投递，并在远端把既有同名 vhost 备份为 `.pre-deploy` 后安装（若服务器上仍是旧主
  `accounts.fde2e.com.conf`，会先备份再覆盖为重定向 conf）、三份 vhost 一起 `nginx -t`
  与 reload；失败时回滚三份（原本不存在的旧域 conf 直接删除）。
- 手工上线：
  ```bash
  sudo install -m 644 deploy/hive/nginx/account.fde2e.com.conf \
    /opt/1panel/apps/openresty/openresty/conf/conf.d/account.fde2e.com.conf
  sudo install -m 644 deploy/hive/nginx/accounts.fde2e.com.conf \
    /opt/1panel/apps/openresty/openresty/conf/conf.d/accounts.fde2e.com.conf
  sudo docker exec <1Panel-openresty-容器> nginx -t && sudo docker exec <1Panel-openresty-容器> nginx -s reload
  ```
- 上线断言：
  ```bash
  curl -fsS https://account.fde2e.com/healthz                      # {"ok":true}
  curl -fsS https://account.fde2e.com/.well-known/openid-configuration | grep account.fde2e.com
  curl -s -o /dev/null -w '%{http_code}\n' https://account.fde2e.com/api/admin/accounts   # 404
  curl -sI https://accounts.fde2e.com/healthz | grep -i '^location: https://account.fde2e.com/healthz' # 旧域 302 保留 path+query
  curl -s -o /dev/null -w '%{http_code}\n' https://hive.fde2e.com/.well-known/openid-configuration # 410
  curl -s -o /dev/null -w '%{http_code}\n' https://hive.fde2e.com/         # 200（SPA HTML）
  curl -s -o /dev/null -w '%{http_code}\n' https://hive.fde2e.com/login    # 200（SPA HTML）
  ```
  （hive 页面（含 `/login`）不做 302：未登录由 SPA 渲染 Hive 登录页（品牌 Hive 管理端 +
  「使用 FDE2E 账户登录」→ `account.fde2e.com`）；nginx 不再使用 `auth_request` 探针或
  Lua 重定向。accounts 登录后回跳到 hive 页面并携带一次性 `?sso_code=`，由 SPA 根
  `SsoExchangeGate` 调 `POST /api/auth/sso/exchange` 换取 host-only 管理会话并
  `history.replaceState` 清 URL。hive API 未登录仍返回 401；`/api/auth/login` 等密码/通行密钥
  登录端点仍 404。）

## 5. 防火墙（SWAS）

公共 TURN 需要放行（先登记后使用，PORT.md 段外媒体面例外）：

- `3479/tcp`、`3479/udp`
- `49310/49510/udp`（SWAS 端口段格式用斜杠；2026-11-14 由 49350 扩到 49510）
- `20000/20999/tcp`（TCP 隧道 remote_port 段；宿主 iptables DNAT 到 frps 容器）

```bash
aliyun swas-open CreateFirewallRule --RegionId cn-shanghai \
  --InstanceId "$SWAS_INSTANCE_ID" --RuleProtocol Udp --Port 3479 \
  --Remark "hive public TURN (webrtc-worker)"
aliyun swas-open CreateFirewallRule --RegionId cn-shanghai \
  --InstanceId "$SWAS_INSTANCE_ID" --RuleProtocol Tcp --Port 3479 \
  --Remark "hive public TURN TCP fallback"
aliyun swas-open CreateFirewallRule --RegionId cn-shanghai \
  --InstanceId "$SWAS_INSTANCE_ID" --RuleProtocol Udp --Port "49310/49510" \
  --Remark "hive TURN relay range"
aliyun swas-open CreateFirewallRule --RegionId cn-shanghai \
  --InstanceId "$SWAS_INSTANCE_ID" --RuleProtocol Tcp --Port "20000/20999" \
  --Remark "hive TCP tunnel remote_port range"
# 官方通道 frps 控制口（S6b；18080/17001/8807 不放行）
aliyun swas-open CreateFirewallRule --RegionId cn-shanghai \
  --InstanceId "$SWAS_INSTANCE_ID" --RuleProtocol Tcp --Port 13790 \
  --Remark "hive official tunnel frps control (tunnel.fde2e.com)"
```

## 6. 上线验收（生产 smoke）

```bash
curl -fsS https://hive.fde2e.com/healthz                     # {"ok":true}
curl -fsS https://account.fde2e.com/healthz                 # {"ok":true}
curl -fsS https://account.fde2e.com/.well-known/openid-configuration   # issuer = https://account.fde2e.com
curl -s -o /dev/null -w '%{http_code}\n' https://account.fde2e.com/api/admin/accounts  # 404（account 域不代理管理 API）
curl -sI https://accounts.fde2e.com/ | grep -i '^location: https://account.fde2e.com/'  # 旧域 302 → 新域
curl -s -o /dev/null -w '%{http_code}\n' https://hive.fde2e.com/.well-known/openid-configuration # 410（旧端点移除）
curl -s -o /dev/null -w '%{http_code}\n' https://hive.fde2e.com/        # 200 SPA HTML（未登录显示 Hive 登录页）
curl -s -o /dev/null -w '%{http_code}\n' https://hive.fde2e.com/login   # 200 SPA HTML（「使用 FDE2E 账户登录」入口）
curl -s -o /dev/null -w '%{http_code}\n' https://hive.fde2e.com/api/auth/login  # 404（hive 不接受密码直登）
curl -fsS https://hive.fde2e.com/api/auth/registration-policy
curl -fsS https://site.worker.fde2e.com/healthz              # {"ok":true}
curl -fsS https://webrtc.worker.fde2e.com/healthz            # db/coturn 探针
curl -fsS https://auth.worker.fde2e.com/v1/healthz           # {"ok":true}（DB 依赖探活）
curl -i -X POST https://auth.worker.fde2e.com/v1/introspect  # 401 E_SERVICE_AUTH（未签名被拒）
curl -i https://auth.worker.fde2e.com/api/auth/me            # 404（产品面不在该域暴露）
curl -i -X DELETE https://auth.worker.fde2e.com/v1/healthz   # 405（健康口只读）
curl -fsS https://webrtc.fde2e.com/v1/ice                    # 匿名仅 STUN
curl -i https://unregistered.site.fde2e.com/                 # 品牌化 404
```

服务器本机（回环）：`curl -fsS 127.0.0.1:8807/healthz`（tunnel.worker）、
`curl -fsS 127.0.0.1:17001/healthz`（frps）。官方通道全链验收见
`.agents/reports/hive/platform/report.html`（S6b：创建通道 → 本机 frpc 接入 13790 →
`https://<slug>-<username>.site.fde2e.com` 200 且 Host 保真 → 吊销 404 → 配额/审计只读断言）。

TURN 数据面（外网机器）：用 `deploy/webrtc-worker/request-token.mjs` 生成服务签名头，向
`https://webrtc.worker.fde2e.com/v1/turn-credentials` 取临时凭证，再用凭证对
`webrtc.fde2e.com:3479` 做 Allocate（relay 必须落在 49310-49510）。

## 7. 备份

- 数据：`pg_dump -U hive hive`（容器内）→ gzip → 30 天轮转；pgdata 可直接整目录冷备。
- 邮件栈：`mail-backup.sh` 每日生成加密 zip（Stalwart 数据/config/secrets/.env + PG 快照，
  14 天），密码与恢复演练见 `deploy/hive/mail/README.md` §7；与本节的通用 PG 轮转相互独立。
- 配置：`/opt/fde2e/hive/.env`、`secrets/`、compose 与 vhost 模板随仓库/服务器文档留档。
- 恢复：停 api/site/webrtc → `pg_restore` 或替换 pgdata → 起栈 → healthz 断言。

示例 cron（服务器 root）：

```cron
20 3 * * * cd /opt/fde2e/hive && docker compose --env-file .env -f src/deploy/hive/docker-compose.yml exec -T pg \
  pg_dump -U hive hive | gzip > /opt/fde2e/backup/hive/hive-$(date +\%F).sql.gz
```

## 8. 回滚

1. 应用：`HIVE_IMAGE_TAG=<上一 tag> docker compose ... up -d`（镜像仍在本地；否则回滚源码 tag 重建）。
2. vhost：还原 `conf.d/*.conf.bak-*` → `nginx -t` → reload。
3. 证书：旧证书文件保留；`acme.sh --install-cert` 可重装。
4. 全停：`docker compose ... down`（保留 pgdata/卷）。
5. 防火墙规则删除：`aliyun swas-open DeleteFirewallRule --RegionId cn-shanghai --InstanceId ... --RuleId ...`。

## 9. 运维注意

- 健康语义：api `/healthz`（进程）；**auth.worker `/v1/healthz`（DB 依赖探活，与 api `/healthz`
  的进程语义独立）**；site `/healthz`（进程）；webrtc `/healthz`（DB + coturn 探针）；
  tunnel.worker `/healthz`（DB）；frps `/healthz`（进程，127.0.0.1:17001）；
  coturn 健康检查=真实 TURN Allocate + Refresh 释放。
- worker 的 `TURN_PROBE_HOST=coturn`（容器名）；对外 ICE 使用 `webrtc.fde2e.com:3479`。
- 日志：`docker logs fde2e-hive-api`（不含密钥/body；auth worker 的 Cookie/签名/时间戳亦不落日志）；
  site-worker 每请求 JSON 行（含 host/状态/耗时）；
  frps 日志不含通道令牌明文（认证只在 plugin，令牌只存哈希）。
- 内存：2C4G 已高水位（omni 常驻 ~1.3G）；七容器 mem_limit 合计 768m，实测空闲 ~200-300m，
  依赖 4.6G swap 兜底。部署前后用 `docker stats --no-stream` 留证；出现 OOM 先查谁超限。
- **构建内存纪律（2026-11-10 S6b 实证）**：2C4G 上并行构建三镜像会触发全局 OOM，内核曾误杀
  omni-app 的 hermes 进程（容器自动重启，服务未受损）。`deploy.sh` 已内置
  `COMPOSE_PARALLEL_LIMIT=1` 串行构建；手工 `docker compose build` 也必须加同样限制。
- 时钟：TURN 临时凭证 username 前缀是绝对过期时间，worker 与 coturn 必须 NTP 同步。
- 密钥轮换：改 `.env` 后 `docker compose up -d` 重建相关容器；`TURN_SECRET` 轮换会使存量凭证立即失效。

## 10. S6b（官方通道上线，已交付 2026-11-10）

本目录覆盖「服务器上的生产位」。S6b 已落地：

- `tunnel-worker`（127.0.0.1:8807，96m）与 `frps`（13790/tcp 控制口，64m）作为本栈服务上线；
  frps vhost 18080 只在 compose 网络（不发布宿主），plugin 指向 `tunnel-worker:8807`；
  tunnel 迁移写入 hive 同库（`tunnel_channels` / `tunnel_events`）。
- SWAS 放行 13790/tcp；`tunnel.fde2e.com` 由 `*.fde2e.com` 泛解析覆盖。
- 生产全链 E2E：创建一次性通道 → 本机 frpc（TLS + 通道令牌）接入 13790 →
  `https://chat-<username>.site.fde2e.com` 经真实边缘 200（Host 保真）→ 吊销 404；
  错误令牌被 plugin 拒绝；配额/审计只读断言。证据见
  `.agents/reports/hive/platform/report.html`。
- 开发机隧道/自服务域名（`pnpm tunnel:expose` 与 `local-<scope>-hive.fde2e.com`）不在本栈范围内，
  不改变本栈端口（8804-8807 为宿主回环，可直接被 frpc HTTP 代理指向）。

## 11. S6d（auth worker 面，已交付 2026-11-10）

- `auth.worker.fde2e.com` vhost 只暴露 `= /v1/healthz`（GET/HEAD）与 `^~ /v1/`
  （`POST /v1/introspect`），其余 404；反代目标＝`127.0.0.1:8804`（与 hive 同一 api 容器）。
- **认证引擎不抽容器**：better-auth 仍在 `fde2e-hive-api`；本面是服务级核验（服务令牌
  HMAC 签名 + 引擎 `getSession` 读快照），不承载登录/注册/改密。
- 部署增量：**仅需安装新 vhost 并重建 api 镜像**（源码含 `/v1/*` 路由）；**无新端口、
  无新容器、无新 env（复用 `SERVICE_SECRET`）、无 DB 迁移**。deploy.sh 健康断言已含
  `127.0.0.1:8804/v1/healthz`。
- 契约与测试证据见 change `feat-auth-worker-introspect`（归档后位于
  `openspec/changes/archive/`；能力规格 `openspec/specs/auth-worker/spec.md`）。

## 12. 交易网关 pay（change feat-hive-pay，P7）

- 独立进程 `hive serve pay`（容器 `fde2e-hive-pay`，镜像 `fde2e/hive:<tag>` 同 api）：
  只读 `HIVE_PAY_HOST`（compose 内 0.0.0.0）/ `HIVE_PAY_PORT`（8810）/
  `HIVE_PAY_PUBLIC_URL`（默认 `https://pay.fde2e.com`，非 development 必须 https 公网）+
  `AUTH_SECRET`/`BETTER_AUTH_SECRET` + `DATABASE_URL`；只挂 default 网络，无额外卷；
  `mem_limit: 64m` + `GOMEMLIMIT=32MiB`；健康检查 `/healthz`（`/readyz` 走 PG ping）。
- 端口：宿主 `127.0.0.1:${HIVE_PAY_PORT:-8810}`（已登记主仓 `PORT.md`）。
- vhost：`pay.fde2e.com.conf` 复用 `*.fde2e.com` 泛证书；精确白名单 location +
  `location / { return 404; }`；**不使用 `/api/pay/` 前缀**（逐条精确
  `= /api/pay/{submit,create,query,close}`），控制面 `/api/pay/apps*`、`/admin`、
  `/api/admin/*` 一律 404。
- 上线顺序：本地 E2E → `pay.fde2e.com`（服务器上首次创建 `pay.fde2e.com.conf` 为人工动作；
  其后 `deploy-go.sh` 在文件存在时自动更新并备份 `.pre-deploy`）。2026-12-30 已按
  预交付流程走过 `alpha-pay.fde2e.com` 并完成切换，alpha vhost 已清理，不再随部署安装。
- 渠道/支付宝密钥不入 env：存 Hive PG 密文，密钥由 `AUTH_SECRET` 派生 `DerivePayKey`；
  `AUTH_SECRET` 必须异地备份（丢失则密文不可解）。备份随 Hive PG 轮转。
