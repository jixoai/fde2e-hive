# 2026-12-17-contact-hub — Proposal

## Why

官网联系表单与线索后台目前跑在 fde2e 主仓的 Rust `fde2e-core`（SQLite）里，是一个与 Hive
分离的旁路服务：管理员另用一套 `X-Admin-Key`，线索无法进入 Hive 的账号/审计/邮件体系，
也无法复用 Hive 已有的 `contact@fde2e.com` 邮箱与订阅能力。Hive 生产已经是 Go 栈
（`server/` + PostgreSQL + Stalwart），继续维护双后台会造成数据孤岛与两套鉴权。

## What Changes

1. **联系表单后端迁入 Hive Go**：新增 `contact_submissions`（PostgreSQL）与
   `POST /api/contact`（匿名，限流），保留 8 基础键 + 3 画像键与 18 列 CSV 契约。
2. **后台迁入 Hive 控制台**：`/contact` 三栏工作台（筛选 / 列表 / 阅读）+ 实时 SSE
   + `GET/PATCH /api/admin/contact/*` + `GET /api/admin/contact/export`；使用 Hive
   session/CSRF/审计与**能力门**（`contact:read` / `contact:write` / `contact:manage`），
   模块可整体分配给某个账号，不再使用独立 admin token。
3. **订阅管理**：`contact_subscriptions` 表 + 管理 API/UI；订阅邮箱可增删、停用。
4. **表单通知**：新表单提交后，由 `contact@fde2e.com` 把整理后的表单发给全部活跃订阅邮箱
   （Hive 邮件 Outbox 重试，失败不回滚线索）。
5. **contact@ 邮箱**：Hive 启动时幂等开通 `contact@fde2e.com`（agent mailbox，Stalwart），
   并轮询收件箱；外部来信（发件人不在订阅列表）转发给订阅邮箱，订阅邮箱来信不转发，
   避免自循环；按 JMAP email id 去重。
6. **入口切换**：`c.fde2e.com` / `www.fde2e.com` 仅精确 `/api/contact` 反代到 Hive API
   `127.0.0.1:8804`，旧 `/api/contact/*` 返回 410；原
   `www.fde2e.com/admin.html` 301 到 `https://hive.fde2e.com/contact`；fde2e-core 联系
   API 下线（保留只读备份）。
7. **数据迁移**：把 fde2e-core SQLite 现有 submissions 迁移到 Hive PostgreSQL（一次性脚本，
   保留 created_at/status/payload），旧库保留备份。

## Impact

- Affected specs: `contact-hub`（新 capability）
- Affected code: `server/db/migrations/0025_contact_hub.sql`、`server/internal/contact/**`、
  `server/internal/httpapi/contact.go`、`server/internal/config`、`server/cmd/hive/main.go`、
  `apps/web/src/routes/contact-page.tsx`、`router.tsx`、`nav-items.ts`、`deploy/hive/env.example`；
  主仓 `site/contact-us` 与 nginx `c.fde2e.com.conf`、`www` admin redirect。
- 复用：`internal/mail`（邮箱开通）、`internal/webmail`（JMAP 收发）、Hive session/audit。
- 无新端口；PostgreSQL 新表；MX 已指向 Stalwart。
