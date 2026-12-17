# 2026-12-17-contact-hub — Tasks

## 0. 规格

- [x] 0.1 proposal / design / specs 对齐；`openspec validate --strict`
- [x] 0.2 确认 mx/mail 现状：contact@ 未开通；Stalwart JMAP 管理面可用
- [x] 0.3 能力目录：contact:read / contact:write / contact:manage + 前端能力门

## 1. 数据与 Go 服务

- [x] 1.1 migration 0025：submissions / subscriptions / mail_seen / mail_jobs；0026：skipped_auto；0027：基线哨兵；0028：skipped_throttled
- [x] 1.2 `internal/contact`：Submit/List/Patch/Export/Subscriptions/SSE notify
- [x] 1.3 payload 校验：8+3 键、个人必填、截断、旧版 18 列 CSV + 公式/CR 中和；导出支持 ids 子集
- [x] 1.4 outbox：form 通知与重试；失败不回滚线索；全站 30/h + pending job 200 上限
- [x] 1.5 mailbox ensure：contact@ agent mailbox 幂等开通 + owner fail-closed
- [x] 1.6 inbound：unread-only 游标 + `$seen`、订阅/DSN/自动回复排除、去重、持久基线哨兵、失败重试、30/h 转发上限
- [x] 1.7 advisory lock / 单实例保护；撤销 manage/封禁自动停用创建者订阅 + worker 周期兜底

## 2. HTTP 接入

- [x] 2.1 `POST /api/contact` 公开 + IP 限流 + Retry-After + no-store
- [x] 2.2 admin list/patch/export/subscriptions（requireCapability + audit；写需 read+write/manage）
- [x] 2.3 `publicAPIPaths` 只放行 POST /api/contact；OpenAPI 契约 emit/check
- [x] 2.4 config：CONTACT_ENABLED/MAILBOX/POLL/SEED；main 启动 worker
- [x] 2.5 `GET /api/admin/contact/events` SSE：ready/change、30s 能力复核、前端 15s 轮询兜底

## 3. Hive 控制台

- [x] 3.1 `/contact` 邮箱式三栏：左线索箱 / 中紧凑列表 / 右阅读详情
- [x] 3.2 个人画像与企业诊断分块；订阅邮箱增删/停用；列表显示订阅创建者
- [x] 3.3 五态 + 容器查询响应式（1440/768/390）+ 44px 触控 + 导航/路由元信息
- [x] 3.4 前端测试/typecheck/build
- [x] 3.5 列表头导出（按当前筛选计数、0 条禁用）+ 选择模式（全选本页/导出选中/批量归档）；移除可见实时同步文案

## 4. 切换与迁移

- [x] 4.1 www/c.fde2e.com 精确 `/api/contact` → 127.0.0.1:8804；其余 `/api/` 仍 8787
- [x] 4.2 www admin.html 301 → hive.fde2e.com/contact
- [x] 4.3 SQLite → PostgreSQL 迁移脚本 + 备份
- [x] 4.4 Hive env 新键 + 部署
- [x] 4.5 fde2e-core contact API 停用（保留备份/回滚说明）

## 5. 验收

- [x] 5.1 go test/vet/build、spec check 全绿
- [x] 5.2 表单真实提交 → Hive 线索 + 订阅邮箱通知
- [x] 5.3 contact@ 外部来信 → 订阅邮箱转发；订阅邮箱来信不转发
- [x] 5.4 后台状态/CSV/订阅管理真实可用
- [x] 5.5 三轴独立评审（A 安全 / B 功能 / C 视觉）P0/P1=0
- [x] 5.6 归档 change + E2E 报告登记

## 验证记录（2026-12-17 生产）

- 部署：`go-202612172255`；迁移 `schema 28`；`contact@fde2e.com` agent 邮箱 active。
- 旧线索：SQLite 5 行全量迁入，id/created_at/status/payload 保真；备份 `leads.db.pre-hive-20261217T183837Z`。
- 表单：`c.fde2e.com` 与 `www.fde2e.com` 均 201 入库；订阅收件箱收到个人/企业通知。
- 邮件：外部来信 `forwarded`；订阅地址回信 `skipped_subscriber`；持久基线哨兵存在，历史邮件 `skipped_initial`。
- 权限：管理员 `/me` 31 项（contact:* source=admin）；临时普通账号 read+write 可列表/PATCH/导出、订阅写 403；验收后已回收并封禁。撤销 manage/封禁自动停用创建者订阅的 DB 单测通过。
- 前端：三栏工作台 + 容器查询；613 tests、typecheck、build 全绿；1440/768/390 scrollWidth=视口；列表头导出显示筛选条数、0 条禁用、选择模式导出选中；可见「实时同步」文案已移除。
- 滥用边界：表单全站 30/h + pending job 200；入站转发 30/h；Go 全量测试（隔离 PG）通过。
- CSV：旧版 18 列表头/顺序/UTC/CRLF/BOM；`fde2e-leads-2026-12-17.csv`；选中导出 `ids` 子集实测 2 行/666 bytes。
- 入口：`www/admin.html`、`/admin`、`/admin/` → 301 Hive /contact；`/api/contact/*` 旧子路径 → 410。
- 报告：https://alpha-contact-hub-prod.fde2e.com/
