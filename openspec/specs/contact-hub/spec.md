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

联系线索列表、状态流转、CSV 导出、订阅管理与实时事件流 MUST 使用 Hive 既有 session/CSRF/审计，不得再引入独立 admin token。权限 MUST 能力化：`contact:read` 允许列表/导出/订阅查看/事件流，`contact:write` 配合 read 允许状态流转，`contact:manage` 配合 read 允许订阅新增/停用；admin MUST 直通，普通 internal 账号 MUST 按有效能力判定（自身未过期 grants ∪ 所属 active 组织未过期 `org_capability_grants`，同 slug 自身优先、多组织取并集）。

#### Scenario: 非授权访问

- **WHEN** 未登录、非 admin 且有效能力不含 `contact:read` 的账号，或任意 external 账号请求 `/api/admin/contact/submissions`
- **THEN** 返回 401/403，且不返回任何线索数据

### Requirement: contact 能力 internal-only 与后端强制

`contact:*` 为 internal-only（`realm_scope='internal'`），external 客户 MUST NOT 被授予或经组织继承，也不得访问 `/api/admin/contact/*`；组织角色 MUST NOT 参与判定或换取管理端权限。页面入口与动作 MUST 使用 `can("contact:*")`/`CapabilityGate`，后端 MUST 逐端点再次校验（fail-closed）；管理响应 MUST `Cache-Control: no-store`，导出 MUST 为 18 列并中和公式/CR。

#### Scenario: 能力委派

- **WHEN** 管理员给某 internal 账号授予 `contact:read` + `contact:write`（不授予 manage）
- **THEN** 该账号可进入 `/contact`、查看/导出线索并改状态，但看不到订阅管理写操作；
  external 账号即使被组织授予同 slug 请求也会被 403 拒绝（internal-only 能力不可授予 external）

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

### Requirement: 联系线索必须支持多格式导出

`GET /api/admin/contact/export` SHALL 接受 `format` 查询参数，取值
`csv|xlsx|html|pdf|png`（缺省 `csv`）。所有格式 MUST 复用既有
`status/type/q/ids` 过滤、`contact:read` 能力门与 `Cache-Control: no-store`；
非法 format MUST 返回 400 `E_VALIDATION`。导出 MUST 响应
`Content-Disposition: attachment` 且文件名形如 `fde2e-leads-<UTC日期>.<ext>`。
`csv` SHALL 保持 18 列、UTF-8 BOM、CRLF、公式中和契约零变化。导出 MUST 有单次行数
上限（PNG 120、PDF 300、CSV/XLSX/HTML 5000）；超出 MUST 在渲染前返回 400
`E_VALIDATION` 并提示缩小筛选，MUST NOT 在进程内展开无界文档。

#### Scenario: 超出格式行数上限

- **WHEN** 当前筛选命中 301 条，管理员请求 `format=pdf`
- **THEN** 返回 400 `E_VALIDATION`，提示 pdf 单次最多 300 条；不返回部分文件

#### Scenario: 按筛选导出多种格式

- **WHEN** 管理员选择类型=个人、状态=未处理后依次以 `format=csv|xlsx|html|pdf|png` 导出
- **THEN** 每次响应只包含命中筛选的线索；CSV 仍为 18 列契约；XLSX 可被 Excel 打开；
  HTML 为单文件完整文档；PDF 为有效 `%PDF-` 多页矢量文档；PNG 为有效 PNG（宽 1536px）

#### Scenario: 非法格式被拒

- **WHEN** 请求 `format=docx`
- **THEN** 400 `E_VALIDATION`，响应体为 Hive 错误信封，不返回文件内容

### Requirement: 美化导出必须遵循 solid-glass 设计语言

HTML / PDF / PNG / 邮件 HTML MUST 共享同一套取自 `apps/web/vendor/solid-glass.css`
的令牌（背景、玻璃面板 rim/hairline/shade、品牌 teal、warning/success/info/neutral
状态色族），MUST NOT 使用未转义的用户输入构造 HTML。HTML 文档 MUST 内联样式且不依赖
外部资源；MUST 在桌面、平板与移动宽度下可用，并 MUST 使用多列瀑布布局（桌面 3 列、
平板 2 列、手机 1 列）填充卡片高度差，MUST NOT 用等高行网格留下整行空白。导出的卡片
与内部小面 MUST 遵循 solid-glass「完成面在边缘」的材质（rim + hairline + shade），
MUST NOT 给 stat / badge / chip / message / 卡片脚叠加无语义的边框或分隔线；没有内容的
画像 / 部门 / 痛点区块 MUST 省略，来源等重复元信息 MUST 只出现一次。XLSX
「页面来源」MUST 输出人类可读标签（如「联系页 · 个人版」「联系页 v3 · 12 问」），
MUST NOT 输出原始 `page=…;t=…` 追踪串；CSV 的 `openB` 原始列契约 MUST 保持不变。
PDF MUST 内嵌中文字体并输出可检索文本。PNG MUST 按 Pad 标准出图（768pt 逻辑宽 × 2x =
1536px 宽，平板两列、长图），栅格化 MUST 采用分带流式写出以控制内存。

#### Scenario: 真实数据排版

- **WHEN** 使用生产线索（含个人留言/画像、企业 12 问摘要、多部门与痛点、超长文本）
  生成 HTML / PDF / PNG
- **THEN** 中文字符无缺字/乱码；长文本自动换行不溢出卡片；状态徽章颜色与语义一致；
  PDF 文本层可被 `pdftotext` 提取；PNG 尺寸为 1536×N 且明暗对比符合浅色文档

#### Scenario: 瀑布布局与去噪

- **WHEN** 同一批线索同时包含短留言卡片与 12 问企业长卡片
- **THEN** HTML 在桌面/平板/手机分别呈现 3/2/1 列瀑布，短卡片下方不出现整行空白；
  空画像、空部门、空痛点区块不输出；卡片脚不再出现分隔线，来源只出现一次

#### Scenario: 页面来源可读

- **WHEN** 线索的 `openB` 为 `page=contact-personal;mode=personal;t=…`
  或 `page=contact-v3;qs=12;t=…`
- **THEN** XLSX「页面来源」与订阅邮件纯文本显示「联系页 · 个人版」/「联系页 v3 · 12 问」，
  不出现 `page=`、`mode=`、`t=`；CSV 的 `openB` 列仍保持原始值

#### Scenario: 恶意输入不逃逸

- **WHEN** 线索字段包含 `<script>`、`</td>`、引号与表情符号
- **THEN** HTML 中只作为文本出现（转义），PDF/PNG 按字面渲染，不产生脚本或结构破坏

### Requirement: 订阅邮件必须使用统一的 solid-glass HTML 模板

新表单通知与 contact@ 外部来信转发的订阅邮件 MUST 同时提供纯文本正文（保持既有
文本契约，作为降级）与 HTML 正文（`multipart/alternative`）。HTML MUST 为 email-safe：
table 布局、内联样式、无 CSS 变量、无外部资源、CJK 系统字体栈；视觉与导出一致
（solid-glass 面板、品牌 teal 强调、状态徽章）。发件人、主题前缀、收件人集合、
幂等键与重试语义 MUST NOT 改变。

#### Scenario: 新表单通知

- **WHEN** 新线索入库并投递给活跃订阅邮箱
- **THEN** 发出 `text/plain` + `text/html` 双正文邮件；HTML 含线索类型、标题（公司/昵称）、
  联系方式、留言或企业诊断、画像/部门/痛点等原始字段；纯文本仍包含既有全部字段

#### Scenario: 外部来信转发

- **WHEN** contact@ 收到非订阅地址的新邮件并转发给订阅邮箱
- **THEN** 转发副本含 HTML 版本（sourc 发件人/主题/收到时间与正文），原始正文中的
  标签被转义为文本；纯文本转发内容保持既有结构
