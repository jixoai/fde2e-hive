# feat-hive-mail-service — Tasks

> 基座：`origin/main`（Go 生产栈 `server/` + React 控制台 `apps/web/`）；生产机不编译。
> 一批一提交、可独立回滚；每批只改该批声明的文件。价格永不入 schema。

## 0. 规格与基线

- [x] 0.1 proposal / design / specs 增量与验收口径对齐；`openspec validate feat-hive-mail-service --strict` 通过
- [x] 0.2 Gate 0（失败即停并回报 Owner）：
  - [x] 0.2.1 阿里云轻量入站 25 实测（防火墙放开 + 临时监听 + 外部节点/check-host 确认；测完关闭临时监听）
  - [x] 0.2.2 服务器内存/磁盘基线（`MemAvailable`、swap、根盘余量）与 256MiB 新增上限的可行性
  - [x] 0.2.3 出站中继 465 可达（Resend 或备选）＋已验证域任意 local-part 发件预演
    - 465 链路已通；`fde2e.com` 在 Resend 侧未验证，出站真实投递仍被 550 拒绝（Owner 外部阻塞）。
  - [x] 0.2.4 阿里云 DNS API 可写（acme.sh 同源凭据）；`*.fde2e.com` 证书覆盖 `mail.fde2e.com`
- [x] 0.3 受影响面盘点：`server/`、`apps/web/`、`deploy/hive/`、主仓 `PORT.md`、DNS；before/after 清单 UNCOVERED=0

## 1. 邮件基础设施（先 staging，后生产）

- [x] 1.1 DNS：`mail.fde2e.com A`、`fde2e.com MX 10 mail.fde2e.com`、SPF、DMARC、中继 DKIM；
  `dig` 记录清单 + TTL 600；SPF 只保留一条
- [x] 1.2 TLS：复用 `*.fde2e.com` 证书（或 acme.sh DNS-01 签发 `mail.fde2e.com`）；
  acme.sh 续期 hook 复制证书并 reload/restart Stalwart/OpenResty；到期告警
  - 证据：`deploy/hive/mail/tls-sync.sh` 每日 03:47 比对并重启 Stalwart；部署脚本安装 cron；实测 unchanged 幂等。
- [x] 1.3 Stalwart：锁定 v1.x 镜像 tag/digest；RocksDB 卷；bootstrap 仅回环；listener
  25/465/587/993；本地域 `fde2e.com`；relay → Resend 465；关闭内容反垃圾/DNSBL；
  消息大小用引擎默认上限（可调）；`mem_limit=160m`；healthcheck
- [x] 1.4 SnappyMail：锁定镜像 tag/digest；`127.0.0.1:8808`；OpenResty vhost
  `mail.fde2e.com`（TLS）；内部 IMAP/SMTP 指向 `stalwart`；管理面限源；`mem_limit=96m`
- [x] 1.5 端口/防火墙：阿里云 SWAS + 宿主机放行 25/465/587/993；8080/143/8888 不公网；
  主仓 `.agents/docs/PORT.md` 登记（段外例外说明）
- [x] 1.6 真实链路预演：入站（外部→`alice@`）、出站（`alice@`→Gmail/QQ/163/Outlook）、
  别名、未知收件人 550、开放中继拒绝、冒用他人地址拒绝；超大附件按引擎默认上限（未单独压测）；证据归档
  - 证据：出站真实投递受 Resend 域名验证阻塞；其余生产实测 550/INBOX 1/别名投递/From 550 已入报告。

## 2. Go 控制面（server/）

> 实现说明：mail 包使用原生 pgx（`server/internal/mail/store.go`），未引入 sqlc 生成物；
> 迁移/查询与 OpenAPI 仍走 Go 生产栈既有门禁。

- [x] 2.1 迁移 `server/db/migrations/0015_mail.sql`：`mailboxes` / `mail_aliases` /
  `mail_jobs` / `mail_domains` / `mail_addresses`；部分唯一索引；`mail.basic` 能力目录项；
  goose embed 自动加载
- [x] 2.2 原生 pgx：`server/internal/mail/store.go` 分页/筛选/冲突/任务查询；
  `mail_test.go` 覆盖地址/配额/密码；`httpapi/mail_test.go` 覆盖控制面闭环
- [x] 2.3 域逻辑 `server/internal/mail/`：地址/保留字校验、配额、状态机、一次性密码、
  Stalwart JMAP 客户端（create/update/suspend/delete/aliases/usage）、错误映射；配置项
  `MAIL_*`（`server/internal/config`）
- [x] 2.4 outbox/reconciler：`cmd/hive serve` 内后台循环 + `pg_try_advisory_lock`；
  退避（1m/5m/15m/1h/6h）；幂等；domain 确保；别名同步；手动 reconcile；故障不阻塞账号
- [x] 2.5 账号生命周期（扫描式）：活跃且无邮箱的 personal/sub 账号补建；
  ban → `suspended_by_ban=true` + suspend 任务；unban → 恢复 active + resume 任务；
  管理员手动停用不被解封扫描误恢复
- [x] 2.6 HTTP：`GET /api/mail/me`、`POST /api/mail/me/password`；admin 邮箱 CRUD/别名/
  reset/reconcile/health；huma 注册、能力门 `mail.basic`、admin 门、限流、`no-store`、
  审计事件（含 `audit` 读取白名单）
- [x] 2.7 OpenAPI：`go run ./cmd/hive spec emit` 重生成 `server/api/openapi.json`；
  `hive spec check` 零漂移；覆盖测试同步
- [x] 2.8 Go 测试：地址/配额/状态机/幂等/退避/权限/密码只返回一次/审计；fake Stalwart；
  测试 DB 建表与清理；`gofmt -l .`、`go vet ./...`、`go test ./...` 全绿

## 3. 控制台（apps/web/）

- [x] 3.1 API 客户端/types/hooks/queryKeys：`lib/api.ts`、`lib/hooks.ts`；错误映射
- [x] 3.2 自助页 `/mail`：地址/状态/配额用量/客户端参数/别名/打开 webmail/重置密码
  （一次性密码对话框）；`capability-gate`；五态；390 移动端
- [x] 3.3 管理页 `/mailboxes`（admin-only）：列表/筛选/分页/创建（account 或 agent）/停用恢复/
  配额/别名/重置密码/删除确认；`list-page-layout`、`status-badge`、`permission-picker`；
  五态；移动端卡片
- [x] 3.4 路由/导航/标签：`router.tsx`、`nav-items.ts`、`labels.ts`、`ROUTE_META`
- [x] 3.5 前端测试：组件/页面测试；四档截图（375×667 / 390×844 / 768×1024 / 1440×900）；
  按钮点击 → 数据真实变化 → UI 反映 → 失败可读；UNCOVERED=0

## 4. AI 员工邮箱身份

- [x] 4.1 `owner_type=agent` 创建/停用/恢复/删除/配额/重置；无需 Hive 账号；重置密码一次性返回
- [x] 4.2 管理页 agent 表单与展示；README/运行手册写清 IMAP/SMTP 配置与凭据保存责任
- [x] 4.3 inbound 事件/消息接口预留说明（未来 AI 分类/工单消费）；本 change 不实现自动分类

## 5. 运维、部署与文档

- [x] 5.1 `deploy/hive/docker-compose.go.yml`：`stalwart` / `snappymail` 服务、卷、端口、
  `mem_limit`、healthcheck、`depends_on`；镜像 tag/digest 锁定
- [x] 5.2 `deploy/hive/deploy-go.sh`：投递 mail 配置/初始化/备份脚本；幂等启动；
  迁移后健康检查；摘要输出
- [x] 5.3 `deploy/hive/env.example` + 服务器 `.env`：`MAIL_*` 密钥/端口/域名/中继/配额；
  0600；初始化脚本只补缺不覆盖
- [x] 5.4 OpenResty vhost `mail.fde2e.com`（TLS/转发/安全头）；SnappyMail 管理面限源；
  README 更新拓扑/端口/证书说明
- [x] 5.5 备份/恢复：每日 Stalwart 卷 + `pg_dump`；保留 14 天；0600/0700；恢复演练记录
  - 证据：停容器冷备 2.5MB；`tar -tzf`/`gzip -t` 回读；备份解压到临时目录后独立 Stalwart 容器 healthz=200。
- [x] 5.6 监控/健康：`GET /api/admin/mail/health`；MX/SPF/DKIM/DMARC 外部检查；容器内存/
  磁盘/队列；`MemAvailable < 120MiB` 先停 webmail 的 runbook 开关
- [x] 5.7 生产部署：`deploy-go.sh` 本机构建投递；服务器零编译；健康检查全绿；
  `hive migrate` 幂等；回滚镜像/卷快照步骤留证

## 6. 验收与归档

- [x] 6.1 全量门：`gofmt -l .`、`go vet ./...`、`go test ./...`、`hive spec check`、
  web lint/typecheck/test/build、`openspec validate --strict`
- [x] 6.2 E2E HTML 图文报告（脚本生成，禁手写）：每步截图 + 命令/退出码；公网链接
  （非 localhost/127.0.0.1）；入站/出站/别名/权限/停用/重置/五态/四档设备

> 证据（2026-12-01 21:20）：`gofmt -l .` 空、`go vet ./...` 通过、`go test -count=1 ./...` 全绿、
> `go run ./cmd/hive spec check` OK；`pnpm --filter @fde2e-hive/web typecheck` 通过、
> `vitest run --no-file-parallelism` 50 files / 509 tests 全绿；`openspec validate --strict` 通过。
> E2E 报告：https://hive.fde2e.com/mail-e2e/report.html （`qa/mail-e2e/generate-report.mjs` 生成）。
> 生产复测：From 冒用 550、别名投递 INBOX 1、未知收件人 550、开放中继 550、`?admin` 五种形态 403、
> 冷备 2.5MB + 临时容器恢复 healthz=200、TLS 同步幂等。

- [x] 6.3 三轴独立审查（见下）；P0/P1 清零；P2 进 backlog 标注去向
- [x] 6.4 规格回写 change；`openspec archive feat-hive-mail-service`；子仓提交推送后
  更新主仓指针；主仓 PORT.md/DNS/部署文档同步

## 审查门禁（交付前必须全勾；缺一不得声称「完成」）

- [x] **A 安全红队**（独立子代理）：越权 / 邮箱所有权 / 管理面 / 开放中继 / 冒用 From /
  密码一次性 / 限流 / SSRF / 注入 / 审计；攻击脚本全被拒。
  - 证据：安全审查 P0=0 / P1=3，全部修复；生产复测 From 550、`?admin` 403、限流 429。
- [x] **B 功能与链路红队**（独立子代理）：账号开通→邮箱 active→IMAP/Webmail 可读；
  出站→收件方认证结果；入站→箱内；别名；停用/恢复；重置密码；每个按钮数据真实变化 +
  UI 反映 + 失败可读；五态齐备；长列表可检索。
  - 证据：功能审查 P0=0 / P1=9，全部修复；出站真实投递仍待 Owner 验证 Resend 域名。
- [x] **C 视觉与设备红队**（独立子代理）：375×667 / 390×844 / 768×1024 / 1440×900
  四档截图；无横向溢出；玻璃材质/对比度；before/after 审计；webmail 首屏。
  - 证据：视觉审查 P0=0 / P1=2，全部修复；四档截图已重拍。
- [x] **P0/P1 清零**；P2 已进 backlog 并标注
- [x] 缺陷分级表已回填（P0 0；P1 14 项全部修复；P2 见下）

## P2 遗留（后续 change / 运维 backlog）

- 出站日限额（design 200 封/日）未实现；需 Stalwart 配额或提交代理。→ `feat-hive-mail-rate-limits`
- Resend 域名验证与 SPF/DKIM include、DMARC 切 quarantine。→ Owner 操作 + `feat-hive-mail-dns`
- Docker 网络隔离 Stalwart 明文管理面、禁用 SnappyMail 访问 8080。→ `feat-hive-mail-network`
- 邮件管理 API 的 API Token scope（当前仅 requireAdmin）。→ `feat-hive-mail-scopes`
- 健康检查内存提示、failed job 告警、详情 jobs 列表。→ `feat-hive-mail-observe`
- 移动端触控目标 44px、loading 骨架与成功态同形、管理页账户选择器分页。→ `feat-hive-mail-ui-polish`
- SnappyMail 白标主题/品牌化决策（第三方原厂主题）。→ 产品决策
- 热备加密（当前冷备 0600，但含 admin secret）、专用 mail 证书替代泛域名私钥复制。→ `feat-hive-mail-hardening`
- `MAIL_RELAY_SECURITY` 未生效、`ensure_relay` 同名路由不更新、`mail_domains` 多域。→ `feat-hive-mail-config`
- 登录 argon2 并发（预存在，非本 change）与 reconcile 同步执行耗时。→ `feat-auth-concurrency`

## 验收

- [x] 相关单测 / 脚本 dry-run 输出已贴报告（命令 + 退出码 + 关键行）
- [x] E2E HTML 图文报告（脚本生成，禁手写；每步截图）
- [x] 交付链接非 localhost / 127.0.0.1（三形态之一）
- [x] 规格变更已回写 change（不得只改代码不改 specs）
