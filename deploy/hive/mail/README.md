# Hive 工作邮箱（Stalwart + Hive Webmail）运维手册

> 归属：change `feat-hive-mail-service`。控制面在 Go `server/`；数据面在
> Stalwart v1（单二进制）；Webmail 是 Hive 第一方 `/mail`。
>
> **2026-12-03 更新：SnappyMail 已按 Owner 指示永久下线；`mail.fde2e.com` 仅 302 到
> `https://hive.fde2e.com/mail`。生产容器/镜像/数据是否仍保留尚未核实（以服务器
> `docker ps -a` 与 `/opt/fde2e/hive/mail/snappymail` 为准）；Webmail 统一由 Hive
> 第一方 `/mail` 提供。**

## 1. 形态

```
Internet
 ├─ MX fde2e.com → mail.fde2e.com:25 → Stalwart（容器 fde2e-hive-stalwart，仅 mail-net）
 │    ├─ 25/tcp    SMTP 入站（STARTTLS）
 │    ├─ 465/tcp   SMTPS 提交
 │    ├─ 587/tcp   Submission（STARTTLS）
 │    ├─ 993/tcp   IMAPS
 │    └─ 出站 relay → smtp.resend.com:465（隐式 TLS；From 头必须等于认证地址）
 ├─ mail.fde2e.com:443 → OpenResty → 302 https://hive.fde2e.com/mail
 ├─ 127.0.0.1:8809 → Stalwart:8080（JMAP admin；宿主回环发布，不监听 0.0.0.0）
 └─ Hive API / admin-sync ──(mail-net)──> http://stalwart:8080
```

- 容器：`fde2e-hive-stalwart`（`stalwartlabs/stalwart:v1.2.2-alpine`，`mem_limit=160m`）。
  SnappyMail 已于 2026-12-03 永久下线；生产容器/镜像/数据是否仍保留尚未核实
  （以服务器 `docker ps -a` 与 `/opt/fde2e/hive/mail/snappymail` 为准）。
- 网络（2026-12-04）：compose 定义独立 bridge `fde2e-hive_mail-net`（**非** `internal`，
  保证 Stalwart 出站 relay 不断）。成员只有 `stalwart`、`api`、`admin-sync`；Stalwart
  **不加入**默认网络，dataplane/frps 等默认网络容器无法解析或访问 8080 管理面。
- 8080 只发布 `127.0.0.1:${HIVE_MAIL_ADMIN_PORT:-8809}`，不监听 0.0.0.0；容器间只有
  api/admin-sync 经 `mail-net` 访问 `http://stalwart:8080`。
- `pg`/`api`/`stalwart`/`admin-sync` 均 `cap_drop: [NET_RAW]`；Stalwart 保留
  `NET_BIND_SERVICE`，仍可绑定 25/465/587/993。
- 宿主目录：`/opt/fde2e/hive/mail/{stalwart,stalwart-etc,tls,secrets}`；
  备份：`/opt/fde2e/hive/backup/mail`。
- 端口 25/465/587/993 已在阿里云 SWAS 防火墙与主仓 `PORT.md` 登记为段外例外。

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

## 2. DNS（阿里云 DNS，TTL 600）

| 名称 | 类型 | 值 |
|---|---|---|
| `mail.fde2e.com` | A | `47.117.152.3`（泛解析已覆盖） |
| `fde2e.com` | MX 10 | `mail.fde2e.com` |
| `fde2e.com` | TXT | `v=spf1 mx -all`（接 Resend 后按中继要求追加 include） |
| `v1-ed25519-20261201._domainkey` | TXT | Stalwart 生成的 Ed25519 DKIM |
| `v1-rsa-20261201._domainkey` | TXT | Stalwart 生成的 RSA DKIM（长值分两段） |
| `_dmarc` | TXT | `v=DMARC1; p=none; rua=mailto:dmarc@fde2e.com; fo=1` |
| `_imaps._tcp` / `_submissions._tcp` / `_jmap._tcp` | SRV | 客户端自动发现（可选） |

DKIM/SPF/DMARC 的权威来源是 Stalwart 的 `x:Domain/get.dnsZoneFile`；
`configure-stalwart.py` 会把它写到 `/opt/fde2e/hive/mail/dns-zone.txt`。

## 3. 首次/重建

前置：`deploy-go.sh` 已把 `docker-compose.go.yml`、本目录脚本、`nginx/mail.fde2e.com.conf`、
`mail-backup.sh`/`mail-tls-sync.sh`/`mail-cert-reload.sh`/`mail-issue-cert.sh` 与
`/etc/cron.d/fde2e-hive-mail` 投递到服务器；`/opt/fde2e/hive/.env` 已有 `MAIL_*`。

```bash
# 1) 本机发布（含邮件资产；服务器零编译）
bash deploy/hive/deploy-go.sh

# 2) 首次签发专用证书（生产 DNS-01 dns_ali；先 staging 再生产；详见 §7.1）
sudo bash /opt/fde2e/hive/src/deploy/hive/mail/issue-cert.sh --staging --dns dns_ali
sudo bash /opt/fde2e/hive/src/deploy/hive/mail/issue-cert.sh --force --dns dns_ali

# 3) 在服务器 bootstrap（幂等；已初始化则只跑配置）
sudo bash /opt/fde2e/hive/src/deploy/hive/mail/bootstrap-stalwart.sh
```

`bootstrap-stalwart.sh` 做：

1. 目录/权限、复制专用 `mail.fde2e.com` 证书到 `mail/tls`（uid 2000，640）；
   专用证书尚未签发时回退泛域名并打印警告，签发后重跑即切换。
2. 若 `stalwart-etc/config.json` 不存在：起临时 bootstrap 容器（127.0.0.1:18080），
   提交 Bootstrap 对象（`defaultHostname=mail.fde2e.com`、`defaultDomain=fde2e.com`、
   RocksDB、关闭 ACME、生成 DKIM），捕获一次性 admin secret，写入 `.env` 与
   `mail/secrets/admin.env`（0600），删除临时容器。
3. 起生产 `stalwart`，等 `127.0.0.1:8809/api/account` 200。
4. `configure-stalwart.py`：TLS 证书对象、Resend Relay 路由、
   `MtaOutboundStrategy.route`（本地→local，其余→resend）、587 listener、
   `postmaster/abuse/dmarc` 别名、关闭内容反垃圾（`SpamSettings.enable=false`）、
   DATA-stage `from-header` Sieve（认证提交的 From 头必须等于 envelope sender）。
5. 重建 Hive API 容器以读取新的 `MAIL_*`；打印健康。

> SnappyMail 已下线，Webmail 由 Hive 第一方 `/mail` 提供；原管理面板/域名 JSON 配置
> （`configure-snappymail.py`）已从本仓库移除，不再执行。

## 3.1 From 头防冒用

Stalwart 的 `MtaStageAuth.mustMatchSender` 只校验 envelope `MAIL FROM`，不校验
可见 `From:` 头。`configure-stalwart.py` 会创建并绑定 DATA-stage 系统脚本
`from-header`：

```sieve
require ["variables", "envelope", "reject"];
if not string :is "${env.authenticated_as}" "" {
    if not address :all :comparator "i;unicode-casemap" :is "from" "${envelope.from}" {
        reject "550 5.7.1 The From header must match the sender address.";
    }
}
```

脚本绑定后需重启 Stalwart 生效。实测：认证用户以 `ceo@fde2e.com` 为 From
提交 → `550 5.7.1`；以自己的地址提交 → 正常投递。外部未认证入站不受影响。

## 4. 环境变量（`/opt/fde2e/hive/.env`，0600）

| 键 | 说明 |
|---|---|
| `MAIL_DOMAIN` / `MAIL_HOSTNAME` | 主域 `fde2e.com` / `mail.fde2e.com`。`MAIL_DOMAIN` 可逗号分隔多个域，首个为主域；附加域当前只校验并以 `active=false` 登记 `mail_domains`，不做投递路由 |
| `MAIL_ADMIN_USER` / `MAIL_ADMIN_PASSWORD` | Stalwart JMAP admin（bootstrap 自动生成 secret） |
| `MAIL_ENGINE_URL` | 容器内 `http://stalwart:8080` |
| `MAIL_RELAY_HOST/PORT/USER/PASSWORD/SECURITY` | 出站中继；默认 Resend 465 隐式 TLS。`MAIL_RELAY_SECURITY` 只接受 `implicit`（默认）/`starttls` |
| `MAIL_AUTO_PROVISION` | 默认 true；reconciler 为活跃账号补建邮箱 |
| `MAIL_DEFAULT_QUOTA_BYTES` / `MAIL_MAX_QUOTA_BYTES` | 512MiB / 2GiB |
| `MAIL_WEBMAIL_URL` | `https://mail.fde2e.com` |
| `HIVE_MAIL_ADMIN_PORT` | 8809（Stalwart 8080 的宿主回环映射；不监听 0.0.0.0） |
| `MAIL_ACME_WEBROOT` / `MAIL_TLS_SRC_DIR` | 可选覆盖：HTTP-01 webroot（默认 `/opt/1panel/.../www/alpha/acme`）与专用证书目录（默认 `.../www/alpha/_ssl`） |

`MAIL_RELAY_PASSWORD` 只由 Stalwart 的 `MtaRouteRelay.auth.secret`
（`EnvironmentVariable`）读取，不落数据仓。

## 5. 出站中继（Resend）

- 当前用 send-only key；**`fde2e.com` 仍需在 Resend 控制台验证**。验证前
  出站会收到 `550 The fde2e.com domain is not verified` 并生成 DSN；
  验证后无需改代码。
- 验证方式：Resend 控制台 → Domains → Add `fde2e.com`，按提示加
  DKIM/SPF/MX 记录；或用 Full-access key 调 `POST /domains` 后写 DNS。
- 换中继：改 `MAIL_RELAY_*` 后重跑 `bootstrap-stalwart.sh`（或
  `python3 configure-stalwart.py`）。脚本按路由名 `resend` 幂等 upsert：已存在时
  只更新漂移的 host/port/user/security，不新建重复路由、不动其它路由；密码始终是
  `EnvironmentVariable` 引用，不读取、不打印。`MtaOutboundStrategy.route` 同步指向
  `resend`。细节见 [RELAY.md](RELAY.md)。

## 6. 健康与内存

- `GET https://hive.fde2e.com/api/admin/mail/health`（admin 会话）返回
  engine/MX/SPF/DMARC/relay/pending/failed，以及进程内存快照
  `memoryAllocBytes`/`memorySysBytes`/`memoryUsedBytes`/`memoryLimitBytes`/`memoryWarning`
  （`memoryUsedBytes` = Sys-HeapReleased；达到 GOMEMLIMIT 的 85% 时 `memoryWarning=true`；
  `memoryLimitBytes=0` 表示未设置限制或显式零预算，此时不告警）。
- 宿主 `MemAvailable < 120MiB` 持续 10 分钟或 OOM：先看 `docker stats` 与健康接口的
  memory 字段，暂停非关键任务或评估迁移到独立小 VPS；绝不静默拖垮 Hive/omni。
- 实测：Stalwart ~64MiB；上限 160m。

## 7. 备份/恢复

```bash
sudo bash /opt/fde2e/hive/bin/mail-backup.sh   # 手动跑一次（会短暂停 Stalwart）
cat /etc/cron.d/fde2e-hive-mail                # 每日 03:17 备份 / 03:47 TLS 同步
```

- 冷备：先 `docker stop` Stalwart，再 tar RocksDB/config/secrets，随后立即启动；
  SMTP 入站在秒级窗口内由发件方重试。
- 产物：`backup/mail/stalwart-<stamp>.tgz`（RocksDB + config + admin secret）
  与 `hive-<stamp>.sql.gz`（控制面 PG）；保留 14 天；0600。
- 回读校验：`tar -tzf` + `gzip -t`；每季度做一次临时容器恢复演练（解包到临时目录、
  独立端口启动 Stalwart、`/healthz/ready` 200）。
- 恢复：停 `stalwart` → 解包 tgz 到 `/opt/fde2e/hive/mail`（保留属主 2000）→
  `psql` 恢复 Hive 库 → `docker compose up -d`；随后用
  `x:Account/get` 与 IMAP 登录抽检。
- TLS：`mail-cert-reload.sh`（每日 03:47 + acme.sh 续期 hook）先 reload OpenResty，
  再调用 `mail-tls-sync.sh` 把专用证书同步到 Stalwart；文件未变化时不重启。
  见 §7.1。

## 7.1 专用证书（mail.fde2e.com，生产 DNS-01 / 备用 HTTP-01）

`mail.fde2e.com` 使用独立证书，不再复制 `*.fde2e.com` 泛域名私钥。生产签发走
Let's Encrypt **DNS-01**（acme.sh `dns_ali`，复用 `*.fde2e.com` 已在用的阿里云 DNS
凭据，凭据只存在 `/root/.acme.sh/account.conf`，不打印）。HTTP-01 仍保留为备用：
境外访问本机 80 会在到达 nginx 前被拦截（staging 实测 403），因此不作为生产路径。

| 项 | 路径 |
|---|---|
| acme.sh home | `/root/.acme.sh`（`acme.sh` 已在 root crontab 03/09/15/21 跑 `--cron`） |
| DNS-01 插件 | `/root/.acme.sh/dnsapi/dns_ali.sh`（`SAVED_Ali_Key` / `SAVED_Ali_Secret` 已存在） |
| HTTP-01 webroot（备用） | `/opt/1panel/apps/openresty/openresty/www/alpha/acme`（容器 `/www/alpha/acme`） |
| nginx 证书 | `/opt/1panel/apps/openresty/openresty/www/alpha/_ssl/mail.fde2e.com.fullchain.pem` / `.key` |
| Stalwart 证书 | `/opt/fde2e/hive/mail/tls/fullchain.pem` / `privkey.pem`（uid 2000，640） |

```bash
# staging：只验证 DNS-01 与域名可达，不安装、不 reload
sudo bash /opt/fde2e/hive/src/deploy/hive/mail/issue-cert.sh --staging --dns dns_ali
# 生产：签发/续期 → 安装到 _ssl → reload nginx → 同步 Stalwart 并等待就绪
sudo bash /opt/fde2e/hive/src/deploy/hive/mail/issue-cert.sh --force --dns dns_ali

# 备用 HTTP-01（仅当境外 80 可达时）
sudo bash /opt/fde2e/hive/src/deploy/hive/mail/issue-cert.sh --staging
sudo bash /opt/fde2e/hive/src/deploy/hive/mail/issue-cert.sh --force

# 验证 nginx（本机绕过代理）
curl --noproxy '*' -sS -o /dev/null -w '%{http_code}\n' https://127.0.0.1/healthz \
  --resolve mail.fde2e.com:443:127.0.0.1 -k
# 验证证书 SAN（应含 DNS:mail.fde2e.com，而不是只有 DNS:*.fde2e.com）
echo | openssl s_client -connect 127.0.0.1:993 -servername mail.fde2e.com 2>/dev/null \
  | openssl x509 -noout -subject -dates -text | grep -A1 'Subject Alternative Name'
# 验证邮件端口（25/587 用 STARTTLS，465/993 隐式 TLS）
echo | openssl s_client -connect 127.0.0.1:465 -servername mail.fde2e.com 2>/dev/null | openssl x509 -noout -subject
echo | openssl s_client -starttls smtp -connect 127.0.0.1:587 -servername mail.fde2e.com 2>/dev/null | openssl x509 -noout -subject
echo | openssl s_client -starttls smtp -connect 127.0.0.1:25 -servername mail.fde2e.com 2>/dev/null | openssl x509 -noout -subject
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8809/healthz/live
```

续期与回滚：

- acme.sh 续期后自动执行 `mail-cert-reload.sh`（per-cert `--reloadcmd`）；
  每日 03:47 的 cron 是兜底，即使某次 reload 失败也会在 24h 内重试并同步。
- DNS-01 不依赖 80；签发只增加/删除 `_acme-challenge.mail.fde2e.com` TXT，
  不改 `*.fde2e.com` 证书与其 `_acme-challenge` 记录。
- 生产证书安装后不要再对同一 `ACME_HOME` 跑 `--staging`：staging 会改写同一个
  acme.sh 证书记录，后续 cron 可能把 staging 证书装到生产。脚本已对此加拒绝保护；
  复验 staging 请使用独立 `ACME_HOME`。
- 若改用 HTTP-01：80 端口必须保持对公网开放，且 `/.well-known/acme-challenge/`
  不能被 301；若云防火墙/运营商阻断 80，HTTP-01 会失败，改用 `--dns dns_ali`。
- 回滚到泛域名（不删专用证书也可）：
  ```bash
  # 1) 恢复 nginx vhost；备份名见 issue-cert.sh 输出的 .pre-cert-<stamp>
  sudo install -m 644 /opt/1panel/apps/openresty/openresty/conf/conf.d/mail.fde2e.com.conf.pre-cert-<stamp> \
    /opt/1panel/apps/openresty/openresty/conf/conf.d/mail.fde2e.com.conf
  sudo docker exec <1Panel-openresty-容器> nginx -t && sudo docker exec <容器> nginx -s reload
  # 2) 让 tls-sync 回退泛域名：临时移走专用证书，再跑同步
  sudo mv .../_ssl/mail.fde2e.com.fullchain.pem .../_ssl/mail.fde2e.com.fullchain.pem.disabled
  sudo mv .../_ssl/mail.fde2e.com.key .../_ssl/mail.fde2e.com.key.disabled
  sudo /opt/fde2e/hive/bin/mail-tls-sync.sh
  ```
- Stalwart 重启窗口为秒级；SMTP 发件方会自动重试，IMAP 客户端短暂断线。

## 8. 排障

| 现象 | 先查 |
|---|---|
| 外部收不到 | `dig MX`；SWAS 25 入站；`docker logs stalwart`/容器 `/var/log`；RCPT 是否 550 |
| 出站被拒 | `x:QueuedMessage/get` 的 status；DSN 正文；Resend 域名验证；中继 key |
| 证书过期/客户端名不匹配 | `echo \| openssl s_client -connect mail.fde2e.com:993 -servername mail.fde2e.com` 的 SAN；`/var/log/fde2e-hive-mail-tls.log`；acme.sh list；issue-cert.sh --staging |
| Webmail 登录失败 | Hive `/mail` 会话、`/api/mail/me`；邮箱密码是否已重置；IMAP 993 直连 `mail.fde2e.com` |
| 邮箱 pending | `mail_jobs` 的 `last_error`；`POST /api/admin/mail/reconcile`；Stalwart admin API |
| 健康 bar 缺项 | API 容器的 `MAIL_ADMIN_PASSWORD` 是否已写入并重建；`/api/admin/mail/health` |
| 内存告警 | `/api/admin/mail/health` 的 memory 字段、`free -h`、`docker stats`；见 §6 |

## 9. 验收证据

- 入站：外部 SMTP → `admin@fde2e.com` / 临时 agent 邮箱 → INBOX（反垃圾关闭后）。
- 出站：Stalwart → `smtp.resend.com:465`；Resend 返回 550 域名未验证（链路通）。
- 防冒用：认证提交 `From: ceo@fde2e.com` → 550 5.7.1；本人 From → 正常。
- 控制面：API 创建 agent → reconciler active → 重置密码 → IMAP 登录 → 删除；
  pending 期别名随 provision 同步；失败任务可重试。
- 备份/恢复：冷备 2.5MB，回读通过，临时容器 healthz=200。
- 截图：`qa/mail-e2e/shots/`（工作邮箱/邮箱管理四档 + webmail 两档）；
  报告：https://hive.fde2e.com/mail-e2e/report.html 。
