# contact-hub Specification

## Purpose

官网联系表单、contact@ 来信与订阅通知的统一中台：线索持久化到 Hive，后台以邮箱式三栏
工作台跟进，订阅者可接收表单与外部来信副本，权限按 contact:read/write/manage 委派。

## Requirements

### Requirement: 联系表单必须由 Hive Go 服务接收并持久化

`POST /api/contact` MUST 由 Hive Go API 匿名接收，校验至少一个字段、company/contact
长度 ≤200、payload 白名单与截断；个人线索（`industry=个人联系` 或 `openB` 含
`page=contact-personal`）MUST 要求 company/contact/openA 非空。成功后 MUST 写入
`contact_submissions` 并返回 201 `{ok:true,id}`；通知失败 MUST NOT 回滚线索。

#### Scenario: 个人表单提交

- **WHEN** 访客提交昵称/联系方式/留言（可带公司/职务/行业画像）
- **THEN** Hive 返回 201 与 id，后台列表可见该线索，18 列 CSV 含 openA 与画像

### Requirement: 后台必须使用 Hive 会话与管理员权限

联系线索列表、状态流转、CSV 导出、订阅管理与实时事件流 MUST 使用 Hive 既有
session/CSRF/审计，不得再引入独立 admin token。权限 MUST 能力化：`contact:read`
允许列表/导出/订阅查看/事件流，`contact:write` 配合 read 允许状态流转，
`contact:manage` 配合 read 允许订阅新增/停用；admin MUST 直通，普通/子账号 MUST
按有效能力（含父账号继承）判定。页面入口与动作 MUST 使用
`can("contact:*")`/`CapabilityGate`，后端 MUST 对每个端点再次校验（fail-closed）。
管理响应 MUST `Cache-Control: no-store`；导出 MUST 为 18 列并中和公式/CR。

#### Scenario: 能力委派

- **WHEN** 管理员给某账号授予 `contact:read` + `contact:write`（不授予 manage）
- **THEN** 该账号可进入 /contact、查看/导出线索并改状态，但看不到订阅管理写操作

#### Scenario: 非授权访问

- **WHEN** 未登录、非 admin 且无 `contact:read` 的账号请求 `/api/admin/contact/submissions`
- **THEN** 返回 401/403，且不返回任何线索数据

### Requirement: 后台变更必须实时到达已打开的工作台

系统 MUST 提供 `GET /api/admin/contact/events`（SSE，需 `contact:read`）：连接建立后
发送 `ready`，表单提交、状态流转或订阅变更后发送 `change`；连接期间 MUST 每 30s
复核 session 与能力，失效即断开。前端收到 `change` MUST 失效联系线索查询，使列表/
统计/详情无需手动刷新；SSE 不可用时 MUST 降级为 15s 轮询。

#### Scenario: 新线索实时出现

- **WHEN** 管理员打开 /contact 且另一访客提交表单
- **THEN** 列表与「未处理」计数在秒级更新，无需刷新页面或重启服务

### Requirement: 联系工作台必须采用邮箱式三栏布局

后台 MUST 以邮箱工作台为参照：左栏线索箱（筛选/统计/订阅入口）、中栏紧凑列表、
右栏阅读/详情。导出 MUST 位于列表头，显示当前筛选的记录数且 0 条时禁用；MUST 提供
选择模式：全选本页、已选计数、只导出选中项与批量归档，筛选/分页变化即退出选择模式。
实时同步是应用默认能力，MUST NOT 在界面重复显示同步状态文案。布局 MUST 按内容容器
宽度响应，而非仅看视口：容器 ≥900px 显示左栏，≥640px 列表与详情并排；更窄时单栏
切换并保留返回。MUST 覆盖加载、空、错误、权限不足、成功五态；窄屏交互目标 MUST
≥44px；MUST 无横向溢出。

#### Scenario: 桌面与移动

- **WHEN** 管理员分别在 1440、768、390 宽度打开 /contact
- **THEN** 1440 显示三栏，768/390 收为可读的单栏列表与详情，均可返回并操作状态

#### Scenario: 按筛选导出与选中导出

- **WHEN** 列表筛选命中 8 条，管理员点击「导出 8」；或进入选择模式勾选 2 条后点击「导出选中」
- **THEN** 前者导出当前筛选的 8 条，后者只导出选中的 2 条；筛选命中 0 条时导出按钮禁用

### Requirement: 订阅邮箱必须可配置并接收表单通知

管理员 MUST 能新增/停用订阅邮箱（活跃上限 100，地址按 net/mail 严格校验；新增与
重新激活都必须校验上限）。订阅列表 MUST 返回创建者；账号被撤销 `contact:manage`
且无其他来源的 manage，或被封禁时，系统 MUST 自动停用其创建的订阅并写审计；worker
MUST 周期性清扫「创建者封禁/授权过期/已无 manage」的活跃订阅作为兜底；系统/
历史订阅（created_by 为空）不受影响。新表单提交后，系统 MUST 从 `contact@fde2e.com`
向全部活跃订阅邮箱发送整理后的表单（个人含留言/画像，企业含诊断摘要）；发送 MUST
异步重试至成功（每日额度耗尽或临时故障后继续尝试），MUST NOT 阻塞或回滚提交。

#### Scenario: 表单通知

- **WHEN** 新表单提交且存在活跃订阅邮箱
- **THEN** 订阅邮箱收到来自 contact@ 的通知邮件，内容含提交类型与关键字段

#### Scenario: 创建者失去管理能力

- **WHEN** 某账号创建订阅后被撤销 contact:manage（且无继承/管理员旁路）或被封禁
- **THEN** 其创建的订阅自动停用，管理员可在订阅列表看到创建者与停用状态

### Requirement: 匿名表单与入站转发必须有全局滥用边界

除单 IP 限流外，表单提交 MUST 在持久化事务内执行全站滚动 1 小时上限（30 条）与
pending form job 上限（200）；超限 MUST 返回 429 且不落库。contact@ 入站转发 MUST
有滚动 1 小时上限（30 封），超出 MUST 记 `skipped_throttled` 并标记已读，不得无限
重试。worker MUST 先处理入站转发再处理表单 outbox，避免表单积压耗尽共享日额度。

#### Scenario: 分布式提交

- **WHEN** 攻击者轮换大量 IP 在短时间内提交表单
- **THEN** 全站 30 条/小时后返回 429，线索与通知 job 不再增长；合法流量在一小时后恢复

#### Scenario: 入站邮件轰炸

- **WHEN** 外部向 contact@ 连续投递超过 30 封/小时
- **THEN** 前 30 封按规则转发，其余记录 skipped_throttled 并标记已读，不进入重试队列

### Requirement: contact@ 外部来信必须转发给订阅邮箱

Hive MUST 幂等开通并校验 `contact@fde2e.com` 的 agent 归属（owner_ref=contact-hub），
归属不符 MUST fail-closed。worker MUST 只轮询未读 Inbox 并分页处理（不得使用固定
「最新 N 封」窗口），处理后 MUST 标记 `$seen`；对每封新外部邮件：发件人不在订阅列表时
MUST 转发给全部活跃订阅邮箱；发件人在订阅列表、DSN/退信/自动回复时 MUST 跳过；
MUST 按 JMAP email id 去重。首次运行 MUST 以持久哨兵
`__hive_contact_baseline_done__` 建立基线，历史未读记 `skipped_initial`，不转发。
转发失败 MUST 保留可重试状态并在后续轮询重试，不得永久标记为已处理；超过 30 封/小时
的入站转发 MUST 记 `skipped_throttled`。

#### Scenario: 外部来信

- **WHEN** 非订阅地址向 contact@ 发信
- **THEN** 全部活跃订阅邮箱收到转发副本，重复轮询不产生第二封

#### Scenario: 订阅邮箱回信

- **WHEN** 订阅邮箱向 contact@ 发信
- **THEN** 系统不转发，避免循环

### Requirement: 旧线索必须迁移且入口切换可回滚

上线 MUST 把 fde2e-core SQLite 的既有 submissions 迁移到 Hive PostgreSQL（保留
created_at/status/payload），旧库 MUST 保留只读备份；`c.fde2e.com` 与
`www.fde2e.com` MUST 只把精确路径 `/api/contact` 反代到 Hive API，旧
`/api/contact/*` MUST 410，其余 `/api/*` MUST 保持原上游；旧 `www/admin.html`
MUST 301 到 Hive `/contact`。回滚 MUST 只需恢复 nginx 上游与旧 admin，不删除 Hive
新表。

#### Scenario: 切换后旧线索可见

- **WHEN** 完成迁移并打开 Hive /contact
- **THEN** 旧线索按原时间/状态出现，新提交继续入库

### Requirement: contact@ 来信转发必须保留原始收件时间

转发到订阅邮箱的来信副本 MUST 显示原邮件详情中的收件时间。测试夹具中的邮件摘要与详情 MUST 使用一致的固定时间，避免测试结果依赖实际运行日期。

#### Scenario: 转发副本显示原始收件时间

- **GIVEN** contact@ 收到一封详情包含收件时间的外部邮件
- **WHEN** Hive 将邮件转发给活跃订阅者
- **THEN** 转发正文显示详情中的原始收件时间，而非转发执行时间
