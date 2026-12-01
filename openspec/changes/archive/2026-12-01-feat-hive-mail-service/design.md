# Design: feat-hive-mail-service

> 状态：设计稿（2026-12-01）。Owner 已拍板：**人类 + AI 员工**、**部署在现有 Hive 服务器**、
> **关闭内容反垃圾**（未来外置给 AI 决策模型）。

## 0. 结论先行

- **引擎**：Stalwart Mail Server v1.x（单二进制，SMTP/IMAP/JMAP，RocksDB，管理面走 JMAP
  `x:*` 方法）；只做收信、存储、本地投递、认证。**不装 Rspamd/ClamAV，不做内容评分**。
- **出站**：Resend SMTP（已验证域任意发件人）作为默认中继；`MAIL_RELAY_*` 抽象可切
  Mailgun/SES。原因见 §3.2：DirectMail/腾讯 SES 都要求「认证用户 = From」，无法承载
  动态用户邮箱。
- **入站**：`fde2e.com MX 10 mail.fde2e.com` → 现有服务器 25/tcp → Stalwart。
  阿里云轻量只封**出站** 25，入站可在防火墙放开；Gate 0 先实测。
- **控制面**：Hive PG + API + Console；邮箱开通/停用通过 `mail_jobs` outbox 最终一致，
  邮件侧故障不阻塞账号开通。
- **Webmail**：SnappyMail（约 50MB）挂 `mail.fde2e.com`，与 Hive 登录密码分离。
- **AI 员工**：同一 `mailboxes` 实体支持 `owner_type=agent`，无需先建 Hive 账号；凭据一次性
  下发；inbound 消息/事件接口留给后续 AI 分类与工单/会话消费。
- **内存**：引擎 ≤160MB、webmail ≤96MB 硬限额；当前可用 407Mi，预期新增占用 100–150Mi。
  这不是「引擎要 100MB」的问题，而是整栈上限与宿主余量的纪律。

## 1. 基线事实（2026-12-01 实测）

### 1.1 DNS 与账号

- `fde2e.com`：**无 MX、无 SPF、无 DMARC**；A = `47.117.152.3`（阿里云轻量，上海）。
- Hive 账号 `email` 为合成占位 `username@users.hive.internal`；OpenAPI 标注「不真实收信」。
- 产品口径：Hive = 密钥管理、**工作邮箱**与工作手机互联、信息公示与数据存储。

### 1.2 服务器

- 阿里云轻量 2C4G（SWAS，cn-shanghai），Alibaba Cloud Linux 3；根盘 49G，已用 35G，可用 13G。
- `free -h`：total 3.5Gi，used 3.1Gi，**available 407Mi**；swap 4.5Gi，已用 961Mi。
- 现有容器（部分）：omni-app ~898MiB、skills-mind ~385MiB、bugsink ~230MiB、hive-api
  ~17MiB（limit 48MiB）、hive-pg ~27MiB（limit 128MiB）。宿主机已处高位。
- **结论**：邮件栈必须硬限额、低内存选型、可降级（先停 webmail，保住邮件引擎）。

### 1.3 出站 25 与中继

- 阿里云轻量**封出站 TCP 25，且官方不支持解封**（建议 465 连第三方）；入站 25 由防火墙控制，
  可放开，但须 Gate 0 实测。
- 阿里云 DirectMail：SMTP 认证用户名必须等于 From/MAIL FROM，**无法为动态用户地址逐一代发**；
  腾讯云 SES 同样要求发信地址（每域最多 10 个）。故不能用它们承载 `alice@fde2e.com`。
- Resend：验证域后**可用该域任意 local-part 作为 From**，SMTP `smtp.resend.com:465`，
  用户名 `resend`，密码 = API key。Mailgun 也允许任意 From（envelope 必须是已验证域），
  作为备选中继。

### 1.4 引擎管理面

- Stalwart v1 起，旧 `/api/v1` REST 管理面移除；配置与账号走 JMAP `/jmap`，使用
  `urn:stalwart:jmap` 的 `x:*` 方法（如 `x:Account/set`、`x:Domain/set`）。
- 首启为 bootstrap 模式（8080，明文，仅初始化），可用 Bootstrap 对象/向导落 `config.json`
  指向 RocksDB；之后配置对象在数据仓中。初始化必须只绑回环，完成后关闭 bootstrap。
- 镜像锁定 `stalwartlabs/stalwart:v1.x`（精确 tag/digest，不用 `latest`）。

## 2. 架构

```
Internet
 ├─ MX fde2e.com → mail.fde2e.com (47.117.152.3:25)
 │    └─ Stalwart (container; mem_limit 160m)
 │         ├─ 本地投递 → RocksDB volume（按 mailbox 配额）
 │         ├─ 入站认证：SPF/DKIM/DMARC 校验（只认证，不做内容反垃圾）
 │         └─ 出站 relay → smtp.resend.com:465（隐式 TLS；任意 @fde2e.com From）
 ├─ mail.fde2e.com:443 → OpenResty → 127.0.0.1:8808 SnappyMail (mem_limit 96m)
 │    └─ 容器内 IMAP/SMTP → stalwart:143/587（Docker 网络，不发布公网）
 ├─ mail.fde2e.com:465/993/587 → Stalwart（SMTPS/IMAPS/Submission，TLS）
 └─ Hive API (container) ── JMAP admin (http://stalwart:8080) ──┐
      ├─ PG: mailboxes / mail_aliases / mail_jobs / audit      │
      ├─ reconciler（outbox，幂等，退避重试）──────────────────┘
      └─ Console: /mail（自助） /mailboxes（管理）
```

**边界**：邮件引擎是「数据面」；Hive 是「控制面 + 产品面」。Hive 不代理 SMTP/IMAP 流量，
只做开通、配额、别名、凭据、审计与展示。

## 3. 选型

### 3.1 邮件引擎

| 方案 | 语言/形态 | 内存 | 管理面 | 结论 |
|---|---|---|---|---|
| **Stalwart v1** | Rust 单二进制 | ~60–150MB | JMAP `x:*`，多域/配额/别名/DKIM | **选** |
| Maddy | Go 单二进制 | ~20–60MB | CLI/SQL，无正式管理 API | 备选（若 Stalwart 初始化受阻） |
| docker-mailserver | Postfix/Dovecot | ~150–300MB | `setup` CLI | 不选（组件多、无 API） |
| Mailcow | 多容器 | ≥2–4GB | 有 API | 不选（2C4G 扛不住） |
| 自研 Go 内核 | — | 低 | 自定 | **不做**：SMTP/IMAP/MIME/TLS/反伪造边界不值得自研 |

不选 DirectMail/腾讯 SES 的原因不是功能，而是**发件人模型**：它们要求认证用户 = From，
最多每域 10 个发信地址；我们要的是「每个账号/每个 agent 一个地址」。

### 3.2 出站中继

| 方案 | 任意 From | 中国可达 | 结论 |
|---|---|---|---|
| **Resend SMTP** | 是（已验证域任意地址） | 465 出站可测 | **默认** |
| Mailgun | 是（envelope 必须已验证域） | 465 可测 | 备选 |
| Amazon SES | 是（已验证域；需 production） | 新加坡/东京可测 | 备选 |
| 阿里 DirectMail / 腾讯 SES | 否（逐地址） | 好 | 不选 |

Stalwart 配置一个 relay route（非本地域全部走中继）；本地域之间仍本地投递。中继凭据只进
`.env`（`MAIL_RELAY_*`），不入库、不下发前端。换中继只改 env + DNS 记录，不改代码。

### 3.3 Webmail

| 方案 | 内存 | 说明 | 结论 |
|---|---|---|---|
| **SnappyMail** | ~50MB（PHP-FPM+nginx） | 无数据库、现代 UI、IMAP/SMTP | **选** |
| Roundcube | ~50–100MB | 成熟但 UI 旧、需 DB | 备选 |
| Bulwark | ~150MB+（Node） | JMAP 原生，但内存高 | 不选（首版） |
| Hive 原生邮件 UI | 无额外进程 | 产品体验最好，但工作量大 | 二期 |

SnappyMail 只做「浏览器里的收发」；Hive 不自研 MIME/富文本/附件安全边界。

### 3.4 反垃圾

- **关闭内容反垃圾**：不部署 Rspamd/SpamAssassin/ClamAV，不启用 DNSBL/内容评分，邮件全量投递。
- 保留 SPF/DKIM/DMARC **认证**（防伪造，不是内容反垃圾；也是 DMARC 聚合报告的前提）。
- 预留外置 AI 分类：inbound 消息/事件接口（JMAP 事件或 IMAP IDLE + 消息元数据）供未来
  AI 服务消费，由它决定打标、移动、隔离或转工单。首版不实现分类动作。
- 风险由 Owner 接受：垃圾邮件/恶意附件会进箱；用配额、消息大小上限、发件速率与备份控制
  影响面。

## 4. 数据模型

新增 `server/db/migrations/0015_mail.sql`，时间一律 `timestamptz`，无价格字段。

### 4.1 mail_domains

| 列 | 类型 | 说明 |
|---|---|---|
| id | uuid PK | |
| domain | text UNIQUE | 首版 `fde2e.com` |
| provider | text | `stalwart` |
| active | boolean | 默认 true |
| created_at / updated_at | timestamptz | |

### 4.2 mailboxes

| 列 | 类型 | 说明 |
|---|---|---|
| id | uuid PK | |
| address | text | 完整地址，小写归一 |
| local_part | text | `address` 的 local part |
| domain | text | 首版 `fde2e.com` |
| owner_type | text CHECK | `account` / `agent` |
| owner_account_id | text | `owner_type=account` 时必填（"user".id） |
| owner_ref | text | `owner_type=agent` 时必填（如 `echo`） |
| display_name | text | 展示名（From 名） |
| status | text CHECK | `pending` / `active` / `suspended` / `deleted` |
| quota_bytes | bigint | 默认 `MAIL_DEFAULT_QUOTA_BYTES`（512MiB） |
| used_bytes | bigint | 由 usage 同步任务回写（可 NULL） |
| provider_account_id | text | Stalwart 账户 id/name |
| password_set_at | timestamptz | 最近重置时间；不存明文 |
| created_by / created_at / updated_at | | |

唯一性：`UNIQUE (address) WHERE status <> 'deleted'`；同一 `owner_account_id` 同时最多一个
非 deleted 邮箱（部分唯一索引）。`owner_type` 与 owner 字段的 CHECK 约束成对。

### 4.3 mail_aliases

| 列 | 类型 | 说明 |
|---|---|---|
| id | uuid PK | |
| address | text | 别名完整地址 |
| mailbox_id | uuid FK | 投递目标 |
| status | text CHECK | `active` / `deleted` |
| created_by / created_at | | |

唯一性：别名地址在「mailboxes + mail_aliases」的非 deleted 集合内全局唯一。首版别名只收不发；
`postmaster@`、`abuse@` 建议建为指向管理员的别名。

### 4.4 mail_jobs（outbox）

| 列 | 类型 | 说明 |
|---|---|---|
| id | uuid PK | |
| action | text CHECK | `provision` / `update` / `suspend` / `resume` / `delete` / `alias_sync` |
| mailbox_id | uuid FK NULL | 别名任务可为空 |
| payload | jsonb | 幂等所需字段快照 |
| status | text CHECK | `pending` / `running` / `done` / `failed` |
| attempts | int | 默认 0 |
| last_error | text | 截断 |
| next_attempt_at | timestamptz | 退避 |
| created_at / updated_at | | |

索引：`(status, next_attempt_at)`；同一 mailbox 同一 action 的 pending 任务去重（部分唯一）。

### 4.5 能力与审计

- `account_capabilities.source` 保持 `manual | invite | plan`；邮箱开通时以 `source='manual'`
  授予 `mail.basic`，系统不自动回收（停用/删除后自助接口按邮箱状态拒绝，能力行留作审计）。
- 审计事件走现有审计表：`mail.mailbox.create|suspend|resume|delete|password.reset`、
  `mail.alias.create|delete`、`mail.reconcile.run`。
- **不存**人类邮箱明文密码；agent 邮箱凭据同样只在创建/重置响应中出现一次（需要长期凭据时
  由 agent 运行时自己的 secret store 保存，后续再加受控内部接口）。

### 4.6 地址规则

- local part：小写归一；3–64 字符；`[a-z0-9]` 开头；允许 `[a-z0-9._-]`，不允许首尾点/连字符、
  连续点；保留字（`postmaster`、`abuse`、`admin`、`root`、`mailer-daemon`、`hostmaster`、
  `webmaster`）只允许管理员建别名，不允许建普通邮箱。
- 账号型邮箱默认 `address = username@fde2e.com`（用户名为 3–30 位字母数字，天然合法）；
  agent 邮箱 local part 由管理员指定，允许连字符（如 `customer-support`）。

## 5. 控制面 API

所有响应 JSON；错误沿用现有 `E_*` 体系；密码类字段只出现一次。

### 5.1 自助面（登录 + `mail.basic`）

| 方法/路径 | 行为 |
|---|---|
| `GET /api/mail/me` | 返回当前账号邮箱：地址、状态、配额/用量、别名、webmail URL、IMAP/SMTP 参数；无邮箱返回 404 `E_MAIL_NOT_FOUND`（前端显示空态） |
| `POST /api/mail/me/password` | 校验当前 Hive 密码；生成新邮箱密码，调 Stalwart 更新，返回一次性明文；写审计；限流 5/h/用户 |

密码重置后的响应 MUST 带 `oneTimePassword` 与 `passwordSetAt`；日志/审计不得记录明文。

### 5.2 管理面（admin）

| 方法/路径 | 行为 |
|---|---|
| `GET /api/admin/mailboxes` | 分页列表；筛选 `status` / `ownerType` / `q`；返回 owner 展示信息与用量 |
| `POST /api/admin/mailboxes` | 创建：`ownerType` + `ownerAccountId` 或 `ownerRef`、`localPart?`、`displayName?`、`quotaBytes?`；返回 201 + 状态（pending/active）；**不返回密码**，密码由重置接口一次性下发 |
| `GET /api/admin/mailboxes/:id` | 详情（含 aliases） |
| `PATCH /api/admin/mailboxes/:id` | 改 `displayName` / `quotaBytes` / `status`（suspend/resume） |
| `DELETE /api/admin/mailboxes/:id` | 需 `confirmAddress` 等于地址；软删 + 销毁 Stalwart 账户；地址保留至销毁成功；写审计 |
| `POST /api/admin/mailboxes/:id/reset-password` | 管理员重置；返回一次性明文；写审计 |
| `GET /api/admin/mail-aliases` | 列表（可按 mailboxId 过滤） |
| `POST /api/admin/mail-aliases` | 创建别名（地址 + mailboxId） |
| `DELETE /api/admin/mail-aliases/:id` | 删除别名（软删 + Stalwart 同步） |
| `POST /api/admin/mail/reconcile` | 手动触发一次 reconciler；返回 ok；与后台循环进程内互斥，写 `mail.reconcile.run` 审计 |
| `POST /api/admin/mail/jobs/retry` | 把 `failed` 任务重置为 `pending`（可带 `mailboxId`）；写 `mail.jobs.retry` 审计 |
| `GET /api/admin/mail/health` | 引擎/JMAP、出站中继 TCP、MX/DNS、pending/failed jobs；容器内存提示为 P2 |

管理面只允许 `admin` 角色；所有写操作写审计；创建/重置密码响应设置 `Cache-Control: no-store`。

### 5.3 OpenAPI 与 CLI

- 操作由 Go 侧 huma 注册（`server/internal/httpapi/mail*.go`）；改端点后跑
  `go run ./cmd/hive spec emit` 重生成 `server/api/openapi.json`，`go run ./cmd/hive spec check`
  保持零漂移；`server/internal/spec` 的覆盖测试随操作数同步。

## 6. 开通/回收（最终一致）

1. **账号扫描**：reconciler 周期性查询活跃且无邮箱的 `personal/sub` 账号，在同一事务内补建
   `mailboxes(status='pending')` + `mail_jobs(action='provision')`；**不修改账号开通事务**，
   邮件侧故障不影响建号。
2. **reconciler** 在 `cmd/hive serve` 进程内以 `pg_try_advisory_lock` 单实例运行（测试直接调用函数）：
   - 取到期 pending 任务 → `running` → 调 Stalwart JMAP：
     确保 domain 存在 → `x:Account/set` 创建/更新账户（name=local_part、domainId、
     credentials=新随机密码、quota）→ 同步 aliases → `mailboxes.status='active'`；
   - 失败：`attempts++`、指数退避（1m/5m/15m/1h/6h，上限 6h）、`last_error` 截断；
     连续失败超阈值标记 `failed` 并在管理面/健康接口暴露。
   - 幂等：地址/账户已存在则更新；删除任务重复执行视为成功。
3. **封禁/解封**：账号 ban → 入队 `suspend`；unban → `resume`。账号删除（若已有）→ `delete`。
4. **别名**：写 Hive 后入队 `alias_sync`；reconciler 同步到 Stalwart（账户 aliases 或
   `x:Alias/*`，以实测为准）。
5. **域名**：reconciler 首次运行确保 `MAIL_DOMAIN` 在 Stalwart 存在；失败则所有邮箱任务退避。
6. **手动兜底**：`POST /api/admin/mail/reconcile`；管理面显示 pending/failed 计数，提供重试。

**一致性口径**：Hive 是邮箱事实源；Stalwart 是投递执行面。允许短时间 Hive active 但
Stalwart 未就绪（显示 pending），不允许 Stalwart 有账户而 Hive 无记录（删除任务兜底）。

## 7. 邮件投递

### 7.1 入站

- MX 10 `mail.fde2e.com`；Stalwart 监听 25/tcp（STARTTLS）。仅接受 `mail_domains` 中 active
  域的收件人；未知收件人在 RCPT 阶段 550 拒绝（无 catch-all，避免退信风暴）。
- 消息大小上限用引擎默认（可调）；连接/并发限制用引擎默认；SPF/DKIM/DMARC 校验结果写入头部，**不据此丢弃**
  （无内容反垃圾；DMARC 先 `p=none`）。
- 别名解析在 Stalwart 内完成；找不到邮箱/别名 → 拒收。`postmaster@`/`abuse@` 必须可投递。

### 7.2 出站

- 非本地域一律 relay 到 `MAIL_RELAY_HOST:MAIL_RELAY_PORT`（默认 `smtp.resend.com:465`，
  隐式 TLS，用户名/密码来自 env）；本地域本地投递。
- From 为邮箱地址；envelope sender 使用同一地址（Resend 允许）；中继做 DKIM；Stalwart 同时
  用自有 selector 签名（双签名，DMARC 任一 aligned 通过）。
- DMARC 策略从 `p=none` 起步，观察 2 周聚合报告后切 `quarantine`（运维动作，不在代码里写死）。
- 每个邮箱可配出站日限额（默认 200 封/日；可由 env 覆盖）；超限拒发并记审计/日志，防账号
  被盗后烧中继信誉。

### 7.3 DNS 记录（实施时以中继控制台下发的值为准）

| 名称 | 类型 | 值/说明 |
|---|---|---|
| `mail.fde2e.com` | A | `47.117.152.3` |
| `fde2e.com` | MX 10 | `mail.fde2e.com` |
| `fde2e.com` | TXT | `v=spf1 include:<relay-spf> -all`（只保留一条 SPF） |
| `<relay-selector>._domainkey.fde2e.com` | TXT | 中继 DKIM |
| `stalwart._domainkey.fde2e.com` | TXT | 引擎 DKIM（如启用自有签名） |
| `_dmarc.fde2e.com` | TXT | `v=DMARC1; p=none; rua=mailto:dmarc@fde2e.com; fo=1` |

TTL 600；全部用阿里云 DNS API（acme.sh 同一套凭据）写入；Gate 0 用 `dig` + 外部节点验证。

### 7.4 TLS

- `mail.fde2e.com` 证书用 acme.sh DNS-01 签发，装到 OpenResty 与 Stalwart 的证书路径；
  续期 hook 复制证书并 reload/restart 对应服务（实测 Stalwart 是否需要重启）。
- 465/993 隐式 TLS；25/587 STARTTLS；禁止明文认证。143 仅容器网络，不发布公网。

## 8. Webmail

- `djmaze/snappymail:v3.2.0`（锁定 tag），容器内 nginx 8888 → 宿主 `127.0.0.1:8808`；
  OpenResty vhost `mail.fde2e.com` 反代 + TLS。
- 容器内 IMAP `stalwart:993`、SMTP `stalwart:465`（隐式 TLS；`verify_peer=false`，仅 Docker 内网）。
- 登录 = 邮箱地址 + 邮箱密码（非 Hive 密码）；Hive 页面提供「打开网页邮箱」与客户端参数。
- SnappyMail 管理面板关闭：OpenResty 拒 `?admin`（无值/带值/混排/百分号编码），应用层
  `allow_admin_panel=Off`；配置落卷，升级不丢。
- 主题/Logo 首版只做标题与主色，完整品牌化放二期。
- 若内存超限或 OOM：先停 SnappyMail（邮件引擎与 IMAP 客户端仍可用），再评估原生 UI/迁移 VPS。

## 9. AI 员工邮箱

- `owner_type='agent'` + `owner_ref`（如 `echo`）即可建 `echo@fde2e.com`，无需 Hive 账号；
  `display_name` 用于 From 展示名。
- 凭据：**重置密码**时一次性返回；创建不返回密码，Hive 不存明文；agent 运行时把凭据放
  自己的 secret store。后续可加 service-token 保护的内部凭据接口（不在本 change）。
- 收发：agent 用标准 IMAP/SMTP（或未来的 JMAP）即可；Hive 不代理邮件流量。
- inbound 事件：首版不实现自动投喂；设计预留「消息事件 → AI 分类/工单/会话」的接口位置。
  未来 AI 反垃圾也走同一事件面：AI 决定打标/移动/隔离，邮件引擎只执行 IMAP/JMAP 动作。

## 10. 安全

- **管理面隔离**：Stalwart 8080 与 SnappyMail 8888 只绑回环/容器网络；Hive API 经 Docker
  网络访问 Stalwart；管理凭据只在 API env。
- **认证/授权**：自助面要求登录 + `mail.basic`；管理面要求 admin 角色；邮箱所有权校验
  （owner_account_id = 当前用户）在 domain 层做，不能只靠路由。
- **密码**：邮箱密码独立、随机 24+ 字符；重置需当前 Hive 密码；一次性展示；日志/审计/错误
  响应不得含明文；响应 `no-store`。
- **开放中继**：必须验证「未认证的 external→external」被拒；认证用户只能以自己的地址发信；
  RCPT 只接受本地域。Stalwart `mustMatchSender` 只校验 envelope，因此 DATA 阶段额外绑定
  `from-header` Sieve：认证提交的可见 `From:` 必须等于 envelope sender，否则 550。
- **速率**：自助重置按账号 5 次/小时（含并发在途，单飞 argon2）；创建/别名管理端限流与
  出站日限额为 P2 backlog（当前由 admin 门、配额与 Resend 账号额度兜底）。
- **TLS**：公网端口不提供明文认证；每日 `mail-tls-sync.sh` 跟随泛证书续期重启 Stalwart；到期监控。
- **审计**：所有管理动作、密码重置、reconcile 与失败任务重试；不记录邮件正文/密码。
- **已知风险（接受）**：无反垃圾/杀毒；恶意附件可能进箱。靠配额、消息大小、出站限额、
  备份与后续 AI 分类降低影响；不承诺 DLP/合规归档。
- **数据**：邮件存储在公司服务器；备份含邮件数据，需 0600 权限与保留期；不接第三方存储。

## 11. 内存与部署预算

| 组件 | `mem_limit` | 预期空闲/低载 | 说明 |
|---|---|---|---|
| Stalwart | 160MiB | 60–120MiB | RocksDB、单进程；不含 ClamAV/Rspamd |
| SnappyMail | 96MiB | 35–60MiB | PHP-FPM + nginx；`MEMORY_LIMIT=64M` |
| **新增合计** | **256MiB 上限** | **100–180MiB** | 当前 available 407Mi，余量约 150–250MiB |

- 宿主 `MemAvailable < 120MiB` 持续 10 分钟或发生 OOM：**先停 SnappyMail**；仍紧张则停邮件
  栈并告警，绝不静默拖垮 Hive/omni。部署脚本与 runbook 写清开关。
- 磁盘：默认配额 512MiB/邮箱、上限 2GiB；13GiB 可用，配额与备份容量纳入监控。
- 生产机不编译：`deploy/hive/deploy-go.sh` 本机构建 Go 镜像并 `docker save|ssh|docker load`；
  Stalwart/SnappyMail 用锁定 tag 的官方镜像 `docker pull`；部署脚本幂等，不覆盖既有 env。
- 端口：25/465/587/993 公网；8080/143/8888 回环/容器；登记主仓 `.agents/docs/PORT.md`。

## 12. 运维

- **部署**：`deploy/hive/docker-compose.go.yml` 增加 `stalwart` / `snappymail` 服务；
  `deploy/hive/deploy-go.sh` 投递 compose/配置/脚本并拉起；`deploy/hive/env.example` 增加
  `MAIL_*`；`deploy/hive/mail/` 放 Stalwart 初始化、SnappyMail 配置、备份/恢复与 E2E 脚本。
- **初始化**：Stalwart bootstrap 只绑回环 → Bootstrap 对象落 `config.json`（RocksDB +
  `mail.fde2e.com` + `fde2e.com` + 自有证书路径，不用 ACME）→ 重启 → JMAP 配置 listener/
  relay/limits → 关闭 bootstrap。
- **密钥**：mail 初始化脚本生成/写入 `MAIL_ADMIN_PASSWORD`、`MAIL_RELAY_PASSWORD`；
  `deploy/hive/env.example` 只放占位符；服务器 `.env` 0600 不入库。
- **备份**：每日 tar Stalwart 数据卷 + `pg_dump` Hive；保留 14 天；每月恢复演练一次；
  备份目录 0700/0600。
- **健康**：容器 healthcheck；`GET /api/admin/mail/health`；MX/SPF/DKIM/DMARC 外部检查；
  队列/延迟/磁盘/内存看板（先用脚本 + 日志，后续进监控）。
- **升级**：锁定镜像 tag；升级前备份；先 staging 验证收发；回滚 = 旧镜像 + 旧卷快照。
- **Runbook**：开通/停用、重置密码、配额、别名、换中继、DNS、证书续期、备份恢复、
  收不到/发不出/进垃圾箱/内存告警的排障步骤。

## 13. 验收

### 13.1 Gate 0（先做，失败即停并回报）

1. 开放 25 入站，起临时监听，用外部节点（check-host.net/另一台机器）确认可达；确认阿里云
   轻量未在边缘拦入站 25。
2. 确认服务器 `MemAvailable` 与磁盘可容纳 256MiB 上限 + 配额；记录基线。
3. 确认 Resend（或备选中继）SMTP 465 从服务器可达，且已验证域可发任意 local-part。
4. 确认阿里云 DNS API 可写（acme.sh 同源凭据），`mail.fde2e.com` 可签发证书。

任一失败：回到 Owner 决定「换 VPS/换中继/调整范围」，不硬扛。

### 13.2 测试矩阵

- **单测**：地址/保留字校验、配额边界、权限（自助/管理员/他人邮箱）、outbox 状态机、
  退避、幂等、密码只返回一次、审计事件。
- **集成**（fake Stalwart provider）：账号开通/封禁/删除 → job → 状态；重复 reconcile 幂等；
  Stalwart 失败 → 账号仍成功、job 退避。
- **真实链路**：
  - 出站：`alice@fde2e.com` → Gmail/QQ/163/Outlook；检查 SPF/DKIM/DMARC 通过（Authentication-
    Results），至少不因认证失败被拒；记录是否进垃圾箱（不承诺）。
  - 入站：上述邮箱回信 → `alice@fde2e.com` 可达 IMAP/Webmail；别名投递；未知收件人 550。
  - 安全：未认证 external→external 被拒；错误密码被拒；停用邮箱认证失败；超大附件被拒。
  - 控制面：Hive 创建/停用/重置 → Stalwart 状态变化；控制台五态；四档截图。
- **视觉/设备**：375×667、390×844、768×1024、1440×900；玻璃材质、对比度、溢出断言。
- **报告**：脚本生成 HTML 图文报告，含每步截图与命令/退出码；公网链接（非 localhost）。

### 13.3 三轴审查

按 `fde2e-delivery-gates`：A 安全红队、B 功能与链路红队、C 视觉与设备红队，各自独立子代理；
P0/P1 清零；P2 进 backlog 标注；证据路径回填 tasks.md。

## 14. 风险与回退

| 风险 | 影响 | 处置/回退 |
|---|---|---|
| 阿里云边缘拦入站 25 | 收信不可用 | Gate 0 先测；失败则换中继入站/独立 VPS；不硬扛 |
| Resend 到 QQ/163 投递差 | 发信进垃圾箱 | 切 Mailgun/SES（只改 env+DNS）；保留测试报告 |
| Stalwart v1 初始化/JMAP 配置复杂 | 上线延期 | 锁定版本、官方文档、staging 预演；备选 Maddy |
| 内存不足/OOM | 宿主服务受影响 | 硬限额 + 先停 webmail + 告警；必要时加 VPS |
| 磁盘被邮件/备份占满 | 投递失败 | 配额 512MiB、备份保留 14 天、磁盘告警 |
| DNS 传播/SPF 冲突 | 退信/进垃圾箱 | TTL 600、先 `p=none`、逐项 dig 验证；SPF 只留一条 |
| 无内容反垃圾 | 垃圾/恶意邮件进箱 | Owner 已接受；配额/大小/速率/备份；后续 AI 外置 |
| 中继账号/域名被滥用 | 域名信誉受损 | 出站日限额、审计、快速停用邮箱/轮换中继 |
| 证书续期失败 | TLS 中断 | 续期 hook + 到期告警 + 手动 DNS-01 兜底 |

## 15. 决策记录

| 决策 | 结论 | 依据 |
|---|---|---|
| 部署位置 | 现有 Hive 服务器 | Owner 2026-12-01 选择；用硬限额与降级控制风险 |
| 服务对象 | 人类 + AI 员工 | Owner 2026-12-01 选择 |
| 反垃圾 | 关闭内容反垃圾，未来外置 AI | Owner 2026-12-01 裁决 |
| 引擎 | Stalwart v1 | 单二进制、JMAP 管理面、多域/配额、低内存；不自研内核 |
| 中继 | Resend 默认，可切 Mailgun/SES | 任意 From + 465 出站；DirectMail/腾讯 SES 逐地址不可行 |
| Webmail | SnappyMail | ~50MB、无 DB、IMAP/SMTP；原生 UI 放二期 |
| 密码 | 邮箱密码独立，一次性展示 | 不与 Hive 登录密码耦合；降低 SSO 改造面 |
| 开通一致性 | outbox + reconciler | 邮件侧故障不阻塞账号；可重试/可审计 |
