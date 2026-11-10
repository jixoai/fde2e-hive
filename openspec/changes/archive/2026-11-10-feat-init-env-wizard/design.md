# Design: feat-init-env-wizard

## 0. 结论与边界

一个单文件向导 `scripts/init-env.mjs`（纯 Node 内置模块，无依赖），把「首次配置」
从「复制模板 + 逐项手填 + 自行保证跨文件一致」收敛为一条命令；同时保留两条既有路径
不被妨碍：① 手工复制 `.env.example` 填好直接启动（各 app 仍是
`node --env-file-if-exists=.env`，缺 .env 不崩）；② `deploy/hive/deploy.sh` 服务器
首建随机生成（本 change 不改其行为）。

- 档位（tier）＝唯一概念：`local`（开发，apps/*/.env）与 `server`（生产，部署 env +
  admin 凭据）。字段集是**代码内清单**，server 档与 `deploy/hive/env.example` 键集合
  **强对齐**（测试钉死，缺一即红）；local 档每个文件的键必须是其 `.env.example`
  中出现过的键（含注释键；测试钉死）。
- 密钥策略：同一档位内**一次生成、多文件共享**；跨文件一致性由向导本身保证（这是
  手工路径最容易错的地方）。运行期发现的「已存在文件」复用其共享密钥（读取不回显），
  避免「先 --local 后 --local --workers」时 worker 文件与既有 api/.env 对不上。
- 安全：0600、密钥零回显（stdout 只列路径与字段名）、`--dry-run` 零副作用、幂等
  （默认不覆盖）。

## 1. 文件与字段集

### 1.1 local 档

| 文件 | 键（新生成态） |
|---|---|
| `apps/api/.env`（必生成） | DATABASE_URL、BETTER_AUTH_SECRET、PORT=15433、HOST=127.0.0.1、WEB_ORIGINS（dev 白名单）、SERVICE_SECRET、SITE_WORKER_BASE_URL、SITE_WORKER_TIMEOUT_MS、TUNNEL_SERVICE_SECRET、TUNNEL_WORKER_BASE_URL、TUNNEL_WORKER_TIMEOUT_MS |
| `apps/site-worker/.env`（--workers） | DATABASE_URL、SERVICE_SECRET、PORT=15440、HOST、SITE_ROUTES_CACHE_TTL_MS、UPSTREAM_TIMEOUT_MS |
| `apps/webrtc-worker/.env`（--workers） | DATABASE_URL、SERVICE_SECRET、TURN_SECRET、TURN_HOST/TURN_PORT/TURN_REALM/TURN_STUN_URL、TURN_TTL_SECONDS、TURN_DEFAULT_CONCURRENT_LIMIT、TURN_DEFAULT_DAILY_LIMIT、SERVICE_SIGNATURE_WINDOW_SECONDS、TURN_PROBE_HOST/PORT/TIMEOUT_MS、PORT=15450、HOST、TRUST_PROXY=false、DB_POOL_MAX |
| `apps/tunnel-worker/.env`（--workers） | DATABASE_URL、TUNNEL_SERVICE_SECRET、SITE_WORKER_BASE_URL、SITE_WORKER_TIMEOUT_MS、SITE_WORKER_SERVICE_SECRET（＝共享 SERVICE_SECRET）、FRPS_VHOST_URL、FRPS_PLUGIN_SECRET、PORT=15470、HOST、三个配额键、TUNNEL_REAP_INTERVAL_MS |

共享不变量（生成态）：
`api.SERVICE_SECRET ＝ site.SERVICE_SECRET ＝ webrtc.SERVICE_SECRET ＝ tunnel.SITE_WORKER_SERVICE_SECRET`；
`api.TUNNEL_SERVICE_SECRET ＝ tunnel.TUNNEL_SERVICE_SECRET`；DATABASE_URL 四文件同值
（docker-compose.dev.yml 的 127.0.0.1:15432/hive）。

### 1.2 server 档

- 部署 env：键集合 = `deploy/hive/env.example` 全量 34 键（POSTGRES_PASSWORD …
  HIVE_IMAGE_TAG，其中 POSTGRES_PASSWORD/BETTER_AUTH_SECRET/SERVICE_SECRET/TURN_SECRET/
  TUNNEL_SERVICE_SECRET/FRPS_PLUGIN_SECRET/FRPS_ADMIN_PASSWORD 为随机生成；
  HIVE_PG_PORT=5433、回环口 8804-8807、DB 预算 10/2/3、NPM_REGISTRY=npmmirror、
  HIVE_IMAGE_TAG=local 等取自模板基线）。
  默认输出 `deploy/hive/.env.generated`（`--out` 可改；**不写 /opt**）。
- `secrets/admin-initial`（0600）：ADMIN_USERNAME、ADMIN_PASSWORD、ADMIN_DISPLAY_NAME；
  位置 = 输出文件同级的 `secrets/` 子目录（默认 `deploy/hive/secrets/admin-initial`，
  目录 0700）。密码回车自动生成（hex(24)，48 字符），也可交互输入（隐藏回显）。

## 2. 密钥生成与一致性

- 熵档：≥32 字符档 = `randomBytes(32).toString("hex")`（64 字符）用于
  BETTER_AUTH_SECRET / SERVICE_SECRET / TUNNEL_SERVICE_SECRET / TURN_SECRET /
  POSTGRES_PASSWORD；FRPS_PLUGIN_SECRET = hex(24)、FRPS_ADMIN_PASSWORD = hex(16)；
  管理员密码 = hex(24)（48 字符，无特殊字符，shell/.env 双安全）。
- **一致性与复用**：共享密钥在「每次运行」内至多生成一次；若目标文件中已存在
  `apps/api/.env` 且本次不覆盖它，则读取其中 `SERVICE_SECRET`/`TUNNEL_SERVICE_SECRET`
  作为共享值供新生成文件复用（缺失才新生成；读取仅限定这两个键，值绝不回显）。
- 幂等语义：目标文件已存在且未 --force ⇒ 跳过并打印「已存在（--force 覆盖）」；
  --force ⇒ 整个档位重新生成（共享值同步重抽，档位内一致性保持）。

## 3. CLI 与交互模型

```
node scripts/init-env.mjs --local [--workers] [--yes] [--force] [--dry-run] [--root <dir>]
node scripts/init-env.mjs --server [--out <path>] [--yes] [--force] [--dry-run] [--root <dir>]
```

- 交互（缺省，需要 TTY）：先问档位（缺省 local），再逐项问档位字段——
  local：数据库 URL、API 端口、是否同时生成三个 worker；server：公网基址
  （BETTER_AUTH_URL，据此派生 BETTER_AUTH_ALLOWED_HOSTS/WEB_ORIGINS）、
  TURN 外部 IP（缺省尝试 `.env.team` 的 SERVER_IP / `TURN_EXTERNAL_IP`，取不到则占位符
  并告警）、是否 npmmirror、管理员用户名/密码（回车自动生成、隐藏输入）/显示名。
- `--yes`：不询问任何问题，全默认（档位缺省 local；--workers 仍须显式给）。
- `--dry-run`：不询问、不写盘，只打印将写入的文件与字段名（值脱敏为不打印）。
- `--root <dir>`：目标仓根（默认＝脚本所在仓根），供测试/试跑隔离使用。
- 组合校验：`--local` 与 `--server` 互斥；`--workers`/`--out` 用在错误档位报用法错
  （exit 2）。

## 4. 安全细节

- 写盘：文件 0600（显式 chmod，不受 umask 影响）、新建目录 0700；
- 零回显：stdout/stderr 不出现任何密钥值（包括管理员的）；摘要只列路径、字段名、
  字段数；`--dry-run` 连字段值都不生成打印（仅名字）；
- 文件头注记号（生成物标识 + 「勿入库」），`.gitignore` 增补 `.env.generated` 与
  `deploy/hive/secrets/` 兜底防误提交。

## 5. 启动期与部署期衔接

- `apps/api/src/config.ts`：DATABASE_URL / BETTER_AUTH_SECRET 缺失（或过短）的
  throw 文案 → 「运行 `pnpm init:env --local` 生成 apps/api/.env，或复制
  apps/api/.env.example 手工填写」/「或 openssl rand -base64 48」。
- `deploy/hive/README.md`：§1 增加可选前置（init-env 生成 → 人工复核 → 上传
  `/opt/fde2e/hive/.env` 与 `secrets/admin-initial` → 跑 deploy.sh）；
  注明 deploy.sh 对已存在 `.env`/`secrets/admin-initial` 一律复用（首建才随机生成），
  因此「先 init-env 再 deploy.sh」不冲突、不覆盖。
- 仓根 `README.md`：Quickstart 两路径（向导一把梭 / 手工 example 逐项填）。

## 6. 测试策略（scripts/init-env.test.mjs，node:test）

全部在 `mkdtemp` 临时目录内跑（`--root` 指向临时仓根）——**绝不写仓内 apps/api/.env**：

1. local 干跑：`--dry-run` 不落盘、stdout 列出文件与字段名；
2. local 实跑（`--local --workers --yes`）：四文件生成、mode 600、必填键齐全、
   跨文件共享密钥一致、每文件键 ⊆ 对应 `.env.example` 已知键集合、
   stdout 哨兵断言（无任何生成的密钥值/管理员密码）；
3. 幂等与 `--force`：二次跑跳过（内容不变），`--force` 重生成（值变、仍 600）；
4. server 档：`deploy/hive/.env.generated` 与 `deploy/hive/secrets/admin-initial`
   生成（600/700）、**键集合与仓内 `deploy/hive/env.example` 全等**（缺一即红）、
   admin 三键齐全、stdout 无密钥；`--server --workers` 报用法错（exit 2）；
5. 复用：预置临时 `apps/api/.env`（含共享密钥哨兵）→ `--local --workers --yes` ⇒
   api 跳过、worker 文件复用其共享值。
