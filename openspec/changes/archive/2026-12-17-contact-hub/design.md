# 2026-12-17-contact-hub — Design

## 1. 数据模型（migrations 0025 → 0028）

```sql
contact_submissions (
  id uuid pk default gen_random_uuid(),
  source text not null default 'form' check (source in ('form','email')),
  company text not null default '',
  industry text not null default '',
  contact_name text not null default '',
  contact text not null default '',
  payload jsonb not null default '{}',
  status text not null default 'new' check (status in ('new','reached','won','archived')),
  email_message_id text unique,          -- inbound email 去重（form 为 null）
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
-- indexes: (status, created_at desc), created_at desc, lower(contact), email_message_id

contact_subscriptions (
  id uuid pk, email text not null unique, active boolean not null default true,
  created_by uuid null references accounts(id) on delete set null,
  created_at, updated_at
);
-- email 存小写；CHECK email = lower(email) AND email ~ 基本格式；活跃上限 100

contact_mail_seen (
  email_id text pk, from_email text, subject text, received_at timestamptz,
  outcome text check (outcome in (
    'forwarded','skipped_subscriber','skipped_initial','skipped_no_subscribers',
    'skipped_self','skipped_auto','skipped_throttled','failed'
  )),
  created_at timestamptz default now()
);
-- 0026 扩展 skipped_auto；0027 插入基线哨兵；0028 扩展 skipped_throttled

contact_mail_jobs (
  id uuid pk, submission_id uuid null references contact_submissions(id) on delete cascade,
  kind text check (kind in ('form','inbound')), status check (pending/running/done/failed),
  attempts int, last_error text, next_attempt_at timestamptz, created_at, updated_at
);
```

## 2. 服务边界

`internal/contact.Service`：
- `Submit(ctx, input)`：校验 + 插入 + `contact_mail_jobs(kind=form)`；返回 id。
- `List/PatchStatus/ExportCSV`：后台查询。
- `Subscriptions/AddSubscription/DeleteSubscription`。
- `Run(ctx)`：启动时 ensure mailbox，随后 ticker 处理 outbox 与 inbound。

`internal/mail`：`CreateMailbox`（owner_type=agent, owner_ref=`contact-hub`）幂等开通
`contact@fde2e.com`；`GetMailboxByAddress` 读取。
`internal/webmail`：`Send` 发送通知/转发；`Mailboxes` 找 Inbox；`Emails/Email` 轮询收件。

## 3. 公开提交 API

`POST /api/contact`（anonymous，20 次/小时/IP）：
```json
{"company":"...","industry":"个人联系","contact":"...","contactName":"...",
 "scale":"","topics":[],"openA":"...","openB":"page=contact-personal;...",
 "profileCompany":"","profileRole":"","profileIndustry":""}
```
- 校验 at-least-one + company/contact ≤200 + payload 白名单/截断（profile≤100）。
- 个人标记（industry=个人联系 或 openB 含 page=contact-personal）必须 company/contact/openA
  非空，否则 `E_CONTACT_INCOMPLETE_PERSONAL` 422。
- 成功后 201 `{ok:true,id}`；通知异步，失败只记录 job，不影响 201。

## 4. 管理 API 与权限模型

### 4.1 能力（capability）设计

| slug | 名称 | risk | 授予后可做 |
|---|---|---|---|
| `contact:read` | 查看联系线索 | read | 列表/详情/搜索/导出 CSV；看到订阅邮箱 |
| `contact:write` | 跟进联系线索 | write | 状态流转（未处理/已跟进/已成交/归档） |
| `contact:manage` | 管理联系订阅 | write | 新增/停用订阅邮箱；查看 contact@ 邮箱状态 |

- admin 角色**直通**全部能力（沿用 Hive `requireAdmin` 旁路）；普通/子账号按
  `ListEffectiveCapabilities`（含父账号继承）判定，**不枚举角色**。
- 页面/导航用 `CapabilityGate` / `can("contact:read")`：无 read 不显示入口；
  状态动作需 read+write，订阅写需 read+manage；后端每个 API 再校验一次（fail-closed）。
- 三项能力落在 migration 的 `contact` 分组；能力目录/账户页的「能力分配」即可把
  「联系我们」模块整体发给某个账号（授予 read+write，敏感订阅再加 manage）。
- 订阅列表返回创建者用户名。撤销某账号的 `contact:manage`（且其已无其他来源的
  manage）或封禁账号时，自动停用其创建的订阅并写 `contact.subscription.remove`
  审计；worker 每 tick 再扫一遍「创建者封禁/过期/已无 manage」的活跃订阅作为兜底，
  覆盖批量替换、授权自然过期等未经过 handler 的路径。系统/历史订阅
  `created_by IS NULL`，不受影响。

### 4.2 端点

| 方法 | 路径 | 能力 |
|---|---|---|
| GET | `/api/admin/contact/submissions?status=&type=&q=&page=&pageSize=` | `contact:read` |
| PATCH | `/api/admin/contact/submissions/{id}` | `contact:read` + `contact:write` |
| GET | `/api/admin/contact/export` | `contact:read` |
| GET | `/api/admin/contact/events`（SSE） | `contact:read` |
| GET | `/api/admin/contact/subscriptions` | `contact:read` |
| POST | `/api/admin/contact/subscriptions` | `contact:read` + `contact:manage` |
| DELETE | `/api/admin/contact/subscriptions/{id}` | `contact:read` + `contact:manage` |

所有写操作走 Hive audit（`contact.submission.update`、`contact.subscription.add/remove`）；
全部响应 `Cache-Control: no-store`。SSE 连接每 30s 复核 session 与能力，事件名为
`ready` / `change`，心跳 20s；前端在 SSE 未连通时降级为 15s 轮询。

## 5. 邮件流

```text
表单提交 → contact_submissions + outbox(form)
         → contact@ 发送「[联系表单] 个人/企业 · 名称」给活跃订阅邮箱

外部邮件 → Stalwart Inbox(contact@)
         → worker 轮询 JMAP（60s）
         → from ∈ subscriptions ? skip : 转发给订阅邮箱（[转发] 原主题）
         → contact_mail_seen 去重（email_id）
```

- 首次运行：持久基线哨兵 `__hive_contact_baseline_done__` 建立后，历史未读邮件记
  `skipped_initial`，避免历史邮件轰炸；基线未完成前不写哨兵，下一 tick 继续。
- 稳态只取未读（`EmailQuery{Unread:true}`）并分页处理；处理后 `SetKeywords $seen`，
  不依赖「最新 N 封」窗口，突发邮件不会被固定窗口永久漏掉。
- 跳过 DSN/退信/自动回复（From local part、主题特征）记为 `skipped_auto`；订阅邮箱回信
  （From 命中）记 `skipped_subscriber`；通知邮件从 contact@ 发出，进入 Sent 不进 Inbox。
- 单实例生产；若多实例，`pg_try_advisory_lock` 保护轮询/发件 outbox。表单通知失败保持
  pending 并指数退避重试；入站转发失败保留 `failed` 记录，下一轮优先重试（每轮最多 20 条）。
- **滥用上限**：匿名表单除 20/h/IP 外，在提交事务内用 advisory lock 校验全站 30/h 与
  pending form job ≤200；入站转发滚动 30/h，超出记 `skipped_throttled` 并标读，不再重试。
  worker 先处理入站再发 form job，入站不会被表单积压挤占。全局上限是硬边界；攻击者仍可
  耗尽它（合法表单短暂 429），但没有 Captcha 时不承诺零影响。
- 附件一期不转发（正文 + 原始发件人/主题/时间），P2 后续补 MIME 转发。

## 6. 后台页面 `/contact`（Hive Web）

- 仅需 `contact:read` 进入；侧栏「业务 → 联系线索」按能力显示，非 admin 亦可。
- **邮箱工作台式三栏**：左栏线索箱（状态/类型计数、订阅入口），中栏紧凑列表（标题/
  当前筛选条数/导出当前筛选/选择模式、搜索、时间、摘要、分页），右栏阅读区（留言/诊断
  正文优先，基本信息、部门结构、繁琐任务、人审/期望、状态控件）。
- 布局按**内容容器宽度**而非视口切换：`@min-[900px]` 显示左栏，`@min-[640px]`
  列表与阅读并排；更窄时列表/阅读单栏切换，详情显示返回按钮。这样全局侧栏展开时
  768 视口不会把阅读区压到约 190px。
- 普通态导出按钮显示当前筛选总数，0 条时禁用；选择模式显示复选框、全选本页、已选计数、
  导出选中（只传 ids）与批量归档。筛选/搜索/分页/页大小变化即退出选择模式，避免跨页
  隐式选择。
- 状态下拉 PATCH（read+write）；订阅抽屉（read+manage 可写，read 只读）。
- 五态：加载骨架、空、错误重试、权限不足、成功；390/768/1440 无横溢；44px 触控目标。
- 复用现有 base-ui/shadcn、solid-glass 令牌、lucide；不手写仿制组件。

## 7. 入口与部署

- `c.fde2e.com.conf`：仅精确 `location = /api/contact` → `127.0.0.1:8804`；
  `/api/contact/*` → 410；其余 `/api/*` 仍回源 `127.0.0.1:8787`；静态页不变。
- `www.fde2e.com` 同样增加精确 `/api/contact` → 8804 与 `/api/contact/` → 410；
  `www/admin.html` → 301 `https://hive.fde2e.com/contact`（旧控制台退役）。
- Hive env 新增：
  `CONTACT_ENABLED=true`、`CONTACT_MAILBOX=contact@fde2e.com`、
  `CONTACT_POLL_SECONDS=60`、`CONTACT_SEED_SUBSCRIBERS=`（可选初始化）。
- 迁移：一次性脚本读取 `/opt/fde2e/data/leads.db`，转成 `contact_submissions` 行
  （保留 id/created_at/status/payload；source=form），旧库只读备份。
- 回滚：nginx 指回 8787 + 恢复旧 admin；Hive 新表保留不删。

## 8. 验收

- Go：`go test ./...`、`go vet`、`spec check`；contact service 单测（校验/去重/订阅排除/18 列）。
- Web：typecheck/build；/contact 五态与 390/768/1440。
- 真实：向 contact@ 发外部邮件 → 订阅邮箱收到转发；订阅邮箱发信 → 不转发；
  表单提交 → 线索入库 + 订阅邮箱收到通知；后台改状态/导出 CSV。
