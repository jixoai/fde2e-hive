# 租户域名体系 · 生产部署（S6 统一执行）

> 本目录交付 `*.site.fde2e.com` 的可执行部署资产；**实际 DNS / 证书 / 容器变更由 S6 统一执行**，
> 本 change 不碰生产。所有密钥走服务器侧 env（600），不入库、不入仓库。

## 0. 组件与拓扑

```
Internet
  │  https://<service>-<username>.site.fde2e.com
  ▼
OpenResty 443（*.site.fde2e.com 证书，DNS-01）
  │  proxy_pass http://127.0.0.1:15440（Host 原样透传）
  ▼
site-worker（本机回环 15440；容器 fde2e-site-worker）
  │  查 site_routes（status=active）→ 反向代理
  ▼
用户上游 http://…（本期 target_kind=channel|upstream 均按 http 代理）
```

hive（`apps/api`）是域名的权威源：申请 → `POST /api/routes`；释放 → `DELETE /api/routes/:host`；
两服务共享 `SERVICE_SECRET` 做 HMAC 服务令牌。

## 1. 前置

- DNS：`*.site.fde2e.com` 的 A/AAAA 指向边缘服务器（见 `certbot/README.md`）。
- 证书：`*.site.fde2e.com`（DNS-01）已签发并落到 OpenResty 证书目录。
- 数据库：为 site-worker 准备库（可与 hive 共库，表名隔离），执行 site 迁移：
  `pnpm db:migrate:site`（或容器内 `node apps/site-worker/src/cli/migrate.ts`）。
- hive 侧配置（`apps/api/.env` 或服务器 env）：
  - `SERVICE_SECRET`（与 site-worker 完全一致，≥32 字符）
  - `SITE_WORKER_BASE_URL=http://127.0.0.1:15440`
  - `SITE_WORKER_TIMEOUT_MS=5000`
  - `SUB_ACCOUNT_LIMIT=5`、`DOMAIN_COOLDOWN_DAYS=30`（按企业策略调整）

## 2. site-worker 容器

```bash
# 服务器部署目录放：仓 checkout + deploy/site/docker-compose.site-worker.yml
docker compose -f deploy/site/docker-compose.site-worker.yml --env-file /etc/fde2e-site-worker.env up -d --build
docker compose -f deploy/site/docker-compose.site-worker.yml ps
curl -fsS http://127.0.0.1:15440/healthz   # {"ok":true}
```

env 文件（`/etc/fde2e-site-worker.env`，600）字段见 `env.example`。

## 3. OpenResty

```bash
install -m 644 deploy/site/nginx/site.fde2e.com.conf /usr/local/openresty/nginx/conf/conf.d/site.fde2e.com.conf
# 按服务器实际路径核对证书路径
sed -i 's#/etc/nginx/certs/site.fde2e.com#<实际证书目录>#g' /usr/local/openresty/nginx/conf/conf.d/site.fde2e.com.conf
openresty -t && openresty -s reload
```

## 4. 验收

1. **未注册域名**：`curl -i https://app-unregistered.site.fde2e.com/` → 404 品牌页，不泄露路由。
2. **申请域名**：hive 管理台「域名管理」申请 `app-<username>`；日志应有
   `domain.apply` 审计与 site-worker `route.create` 事件。
3. **访问**：`curl -fsS https://app-<username>.site.fde2e.com/` → 上游响应；
   `x-site-route-version` 头存在。
4. **释放**：管理台释放 → 立即 404；同域名 30 天内重申请 → `E_DOMAIN_COOLDOWN`。
5. **热更新**：另一实例改目标后，最多 `SITE_ROUTES_CACHE_TTL_MS`（默认 1s）生效。

## 5. 双向对账（运维手册）

hive 是权威源，site-worker 是派生态。任何「域名状态与网关路由不一致」都按以下步骤核对：

```bash
# hive 侧 active 域名（admin 会话 / curl -b）
GET https://hive.fde2e.com/api/domains?all=true&status=active

# site-worker 侧 active 路由（服务令牌；在服务器本机执行）
# 由运维脚本用 SERVICE_SECRET 按 design §4 生成 x-hive-ts/x-hive-sign 后：
GET http://127.0.0.1:15440/api/routes?status=active
```

- 差异处理：hive 有、worker 无 → 用 hive 重新同步（重新 apply 会触发 upsert；
  冲突时看 `site_route_events` 的 `route.conflict`）。
- worker 有、hive 无（active）→ 手工 `DELETE /api/routes/:host` 吊销并记录审计原因。
- 不要直接改 `site_routes` 表绕过审计；紧急情况改完需把操作写入工单。

## 6. 回滚

1. OpenResty 注释/移除 `site.fde2e.com.conf` 并 reload（先切断公网入口）。
2. hive 侧回滚代码/迁移（0003 只新增表，可保留）。
3. site-worker 容器可选停止：`docker compose -f ... down`；路由表保留可重建。
4. 若需彻底停用域名体系：hive 管理台释放全部 active 域名（走正常 release 审计），
   再清理 DNS/证书，避免留下可解析但无网关的域名。
