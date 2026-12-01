# Proposal: feat-hive-mail-service（Hive 工作邮箱）

## Why

Hive 的产品定位是「公司层」：密钥、数据、服务中枢，以及**工作邮箱与工作手机的互联**
（Owner 2026-11-29 角色定义）。但现状是：

- `fde2e.com` 没有任何邮件 DNS（无 MX / SPF / DMARC），外部无法投递；
- Hive 账号的 `email` 是合成占位（`username@users.hive.internal`，OpenAPI 明示「不真实收信」）；
- 密码找回、通知、邀请只能走站内，没有真实邮件通道；
- 未来 AI 员工需要自己的工作邮箱身份（收/发、归属、凭据），当前没有承载。

本 change 把「工作邮箱」做成 Hive 的一等能力：真实 `xxx@fde2e.com` 地址、人类与 AI 员工
共用同一套邮箱实体、Hive 控制面负责开通/停用/配额/审计，邮件数据走成熟单二进制引擎。

## What Changes

- **邮件引擎**：部署 Stalwart Mail Server（单二进制，SMTP/IMAP/JMAP，RocksDB 存储，
  v1.x 锁定版本），只做收信、存储、本地投递与认证；**不部署 Rspamd/ClamAV，不做内容反垃圾**
  （Owner 2026-12-01 裁决：反垃圾未来外置给 AI 决策模型）。
- **出站**：阿里云轻量封出站 25 且不解封；DirectMail 要求 SMTP 认证用户 = From，无法承载
  任意用户地址。出站统一走支持「已验证域任意发件人」的中继（默认 Resend SMTP，
  `MAIL_RELAY_*` 可切换 Mailgun/SES），由中继承担 IP 信誉与 DKIM。
- **DNS/TLS**：`fde2e.com` 增加 MX → `mail.fde2e.com`、SPF、DMARC，按中继控制台写入 DKIM；
  `mail.fde2e.com` 用 acme.sh DNS-01 证书；开放 25/465/587/993，登记主仓 PORT.md。
- **控制面**（Go 服务端 `server/`）：新增 `mailboxes` / `mail_aliases` / `mail_jobs`（outbox）
  等表与查询；周期性 reconciler 为活跃账号补建邮箱、为封禁/解封账号停用/恢复，
  账号开通不等待邮件引擎；自助/管理面 API 走 huma，进 `server/api/openapi.json`；
  所有动作写审计。
- **控制台**：新增「工作邮箱」自助页与「邮箱管理」管理页（shadcn + solid-glass，五态齐全，
  390 移动端可用）；展示地址、状态、配额/用量、IMAP/SMTP 客户端配置、一次性邮箱密码重置。
- **Webmail**：`mail.fde2e.com` 部署轻量 SnappyMail（IMAP/SMTP 前端，约 50MB），
  Hive 页面一键打开；邮箱密码与 Hive 登录密码分离。
- **AI 员工**：邮箱实体支持 `owner_type=agent`（无需先建 Hive 账号），可开通/停用/重置，
  凭据一次性下发；预留 inbound 消息/事件接口，供后续 AI 分类与工单/会话消费。
- **运维**：内存硬限额（引擎 ≤160MB、webmail ≤96MB）、健康检查、每日备份、恢复手册、
  出站/入站 E2E（Gmail/QQ/163/Outlook 互发）与公网图文报告。

## Impact

- **新增依赖**：Stalwart v1（容器）、SnappyMail（容器）；Resend 或同类中继账号。
- **DNS**：`fde2e.com` MX/SPF/DMARC/DKIM；`mail.fde2e.com` A + 证书。不改变现有站点记录。
- **端口**：25/tcp、465/tcp、587/tcp、993/tcp（段外例外，登记 PORT.md）；8080/143/8888 仅回环/容器网络。
- **数据库**：`server/db/migrations/0015_mail.sql`（新表 + capability 来源）；
  `account_capabilities` 为 `mail.basic` 新增来源；新查询进 `server/internal/db/queries`＋sqlcgen。
- **API**：新增自助/管理面操作；`server/api/openapi.json` 由 `hive spec emit` 重生成；
  `hive spec check` 漂移门保持全绿。
- **前端**：新增两个路由与导航项；复用现有 shadcn 组件、`capability-gate`、一次性密码
  对话框与五态组件。
- **部署**：`deploy/hive/docker-compose.go.yml` 新增 Stalwart/SnappyMail 容器；
  `deploy/hive/deploy-go.sh` 增加投递/拉起；`deploy/hive/env.example` 与 mail 初始化/备份脚本
  增加邮件密钥与运维命令。
- **不破坏**：现有账号/子账号/域名/隧道/WebRTC 行为不变；邮箱开通最终一致，不阻塞注册/登录。

## Non-goals

- 不做自研 SMTP/IMAP 内核；不替换成熟邮件引擎。
- 不做内容反垃圾/杀毒/DLP/归档合规；反垃圾外置为未来 AI 服务。
- 不做多租户自定义域名邮箱、日历/通讯录、移动端 App（后续 change）。
- 不做 Hive 登录 SSO 进 webmail；首版邮箱密码独立。
- 不做 Hive 与 AI 员工的完整会话/工单编排；首版只提供邮箱身份、凭据与收发通道。
- 不迁移 DNS 到 Cloudflare；不改变现有 1Panel/OpenResty 站点体系。
- 不承诺进入收件箱（deliverability 由中继与收件方策略决定，用 E2E 实测）。
