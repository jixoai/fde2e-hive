# Design: hive-console-ux-v2

## 1. 设计原则

1. **产品先于页面**：每个页面先回答「用户来这里要完成什么」，再决定放什么数据；没有 job 的数据不上屏。
2. **数字要有解释**：每个指标＝值＋单位＋口径＋对比/上限＋下一步动作；禁止孤立数字。
3. **渐进披露**：列表行＝对象摘要（名称/状态/关键属性/最近活动）；细节进详情抽屉（Sheet），
   不把 12 列字段一次铺开。
4. **人话优先**：用户语言在前，技术标识在后（可复制、可展开）；错误码降级为排障副信息。
5. **状态即设计**：加载/空/错误/权限不足/成功五态是页面的一部分，不是兜底；空态必须给主操作。
6. **一个概念一个家**：同一对象只有一条 canonical 路径与一个组件契约，禁止页内手搓重复块。
7. **材质守恒**：shadcn 官方件 + solid-glass；不自造 blur/rim/glow，不手写仿制。

## 2. 设计流程（OpenDesign 主导）

```
Brief（本文件 §5/§10 即输入）
  → OpenDesign 3 方向（同一信息集，不同 IA/布局语言）
  → vision 子代理评审（可读性/主次/密度/一致性）+ Owner 选向
  → Design Spec（选定方向的逐页规格；组件映射到现有 36 个收编件）
  → 实现（官方件；before/after 成对截图）
  → ui-experience-gate + vision + reviewer 交叉复核
```

**Brief 约束（写进 OpenDesign prompt）**：

- 语言：简体中文；暗色为原态；品牌 teal `oklch(0.78 0.13 166)`；主按钮用 vendor 墨面 `--primary`。
- 材质：solid-glass 面板（`glass-panel` / `bg-card`）；内容区 `data-glass="flat"`。
- 组件：只允许 shadcn base-nova 官方件形态（Button/Card/Table/Sheet/Dialog/Empty/Skeleton/
  Badge/Select/InputGroup/Tabs/Breadcrumb/Sidebar/Chart 等）。不得出现自定义图形语言。
- 视口：1440×900 与 390×844 两档；移动端统一「卡片列表」。
- 数据：只用现有 API 字段（见 `apps/web/src/lib/api.ts` 类型），不得造假数据；缺口标「待接入」。

> 工具事实：OpenDesign daemon 可用；其内置设计系统库不能按 id 挂载（`DESIGN_SYSTEM_NOT_FOUND`），
> 因此视觉约束全部写进 brief，OpenDesign 只负责布局与信息架构创新。

## 3. IA 与导航重排

**问题**：现侧栏「平台/账户/管理」是技术分层，不是用户任务；`WebRTC`、`注册策略`、`能力分配`
是开发者命名。

**新分组（草案，待设计验证）**：

| 分组 | 页面 | 用户语言 |
|---|---|---|
| 概览 | `/` | 工作台（今天要处理什么） |
| 接入 | `/domains`、`/tunnels`、`/webrtc` | 域名与发布 / 内网穿透 / 实时音视频 |
| 安全 | `/tokens`、`/audit` | 访问令牌 / 操作记录 |
| 成员 | `/subaccounts`、`/users`、`/invites`、`/capabilities` | 子账号 / 全部账号 / 邀请 / 权限 |
| 设置 | `/account`、`/settings` | 我的账户 / 注册策略 |

- 面包屑与页面 h1 用同一标题单源（修 `/account`、`/webrtc`、`/` 三处口径不一致）。
- 顶栏作用域切换器保留；当前作用域在内容区以一条可关闭的上下文条呈现（避免「切了不知道在哪」）。
- 导航项带一句话说明（hover/焦点 tooltip），首次访问用一次性引导。

## 4. 统一页面骨架（PageFrame）

```
PageFrame
├─ PageHeader：h1 + 一句目的陈述 + 主操作（1 个）+ 次操作菜单
├─ ContextBar（可选）：作用域/环境/筛选生效提示
├─ MetricBand（可选）：1–4 个 Metric（值/单位/口径/趋势/上限）
├─ Toolbar：搜索 + 筛选 chips（收起进 Dropdown）+ 视图切换 + 刷新
├─ Content：以下四种之一
│   ├─ ResourceDirectory（列表/卡片 + 详情 Sheet）
│   ├─ ActivityFeed（按天分组的时间线）
│   ├─ SettingsForm（分组表单 + 变更摘要 + 保存）
│   └─ Cockpit（指标 + 待办 + 最近活动 + 快捷动作）
└─ Footer：分页/计数/最后更新时间
```

**页面原型（Archetype）分配**：

| 原型 | 页面 |
|---|---|
| Cockpit | `/` |
| ResourceDirectory | `/domains`、`/tunnels`、`/tokens`、`/subaccounts`、`/users`、`/invites`、`/capabilities` |
| ActivityFeed | `/audit` |
| SettingsForm | `/settings`、`/account`、`/webrtc`（凭证 + 引导） |
| Standalone | `/login`、`/register`、`/change-password`、`/cli/authorize`、404 |

## 5. 逐页规格（要点）

### 5.1 `/` 工作台

- **Job**：登录后 10 秒内知道「我是谁、有什么、哪里出问题、下一步做什么」。
- **结构**：问候+身份摘要（可折叠，默认只显示名字/角色人话/作用域）→ 待办与风险（域名待验证、
  通道即将到期、配额接近上限、许可证/密码到期）→ 关键数字带（域名/通道/子账号/令牌，
  每个值带口径与「管理」链接）→ 最近活动（人话摘要，5 条）→ 快捷动作（申请域名/创建通道/签发令牌）。
- **删除**：`hiveowner@users.hive.internal` 等内部标识（收进「技术信息」折叠区）。
- **空态**：新账户看到「三步接入指南」而不是四个 0。
- **待接入**：TURN 日额度——要么接后端，要么不出现在工作台（占位块移到 WebRTC 页）。

### 5.2 `/domains` 域名与发布

- **Job**：把服务发布到公网子域，并知道解析/冷却/归属状态。
- **结构**：域名列表（主域、服务名、完整域名、状态、归属、冷却截止）＋详情 Sheet
  （通道绑定、解析说明、复制、释放）。
- **术语**：`serviceSlug` → 「服务名（域名前缀）」；`fqdn` → 「完整域名」＋复制按钮。
- **危险动作**：释放域名保留键入确认，文案说明「立即断流 + 冷却 24h」。

### 5.3 `/tunnels` 内网穿透

- **Job**：把本机服务安全地暴露到公网；看一眼就知道哪些通道活着。
- **结构**：状态摘要带（生效/已吊销/即将到期/配额）＋列表（名称、子域、本地目标、状态、
  最近活跃）＋详情 Sheet（frpc 配置、令牌仅一次、吊销）＋创建向导（3 步：选域名→定目标→拿配置）。
- **错误**：`E_UNAVAILABLE` → 「内网穿透服务暂时不可用」＋原因（worker 未启动/维护）＋
  「重试」＋「查看状态页」；错误码收进「技术详情」。
- **移动**：卡片列表；配置对话框全屏 Sheet。

### 5.4 `/webrtc` 实时音视频

- **Job**：拿到可用的 TURN/ICE 凭证并知道配额。
- **结构**：一句话解释「这是什么」→ 配额（日额度/并发/滚动窗口人话化）→ 凭证卡
  （有效期、复制 iceServers、倒计时）→ 接入指引（代码片段可折叠，按语言 Tab）。
- **删除**：`STUN 恒定可用`、`RTCPeerConnection` 等裸术语直出；改为「点这里复制到你的客户端」。

### 5.5 `/tokens` 访问令牌

- **Job**：给脚本/CI 发一把可控权限、可吊销的钥匙。
- **结构**：列表（名称、前缀（打码）、作用域人话、最后使用、过期）＋创建向导（名称→作用域
  勾选（按资源分组）→有效期→一次性明文）＋详情 Sheet（吊销、使用记录）。
- **状态**：无令牌 → 引导「创建第一把令牌」；403 → 能力不足说明。

### 5.6 `/audit` 操作记录

- **Job**：回答「谁在什么时候做了什么，是否异常」。
- **结构**：筛选 chips（事件类型/操作者/时间，默认收起）＋按天分组的时间线；
  每行＝人话摘要（「hiveowner 登录成功」）＋对象标签＋相对时间；点开 Sheet 看完整字段，
  技术 id/IP/原始 type 放「技术详情」。
- **后端**：审计事件补 `actorName`、`targetLabel`、`summary`、`severity`；支持 cursor +
  actor/type/时间过滤。

### 5.7 `/subaccounts` 子账号

- **Job**：为团队成员开号、分配能力、封禁/重置。
- **结构**：列表（显示名、用户名、状态、能力数、创建方式、最近登录）＋详情 Sheet（能力勾选、
  重置初始密码、封禁）＋创建向导（用户名→能力→初始密码一次性）。
- **危险动作**：封禁/重置需确认；整套能力保存需「变更摘要」确认（当前无确认）。

### 5.8 `/users` 全部账号（admin）

- **Job**：全站账号治理：搜索、筛选、角色、封禁。
- **结构**：MetricBand（总账号/启用/封禁/子账号）＋列表（显示名、用户名、类型、角色、
  能力数、最近登录）＋列显隐（保留）＋批量 future。
- **角色**：原始 `admin` → 「管理员」；提供「改角色」入口（需后端端点，见 §10）。

### 5.9 `/invites` 邀请

- **Job**：发放/回收邀请码，知道谁用了。
- **结构**：列表（码（打码+复制）、状态、用量/上限、过期、创建者）＋创建（数量/上限/有效期）
  ＋使用记录 Sheet。
- **危险动作**：吊销邀请码从「一句话确认」升级为含影响面的确认（可逆，不键入）。

### 5.10 `/capabilities` 权限分配

- **Job**：给账号配置能力包，理解「给了什么/收回了什么」。
- **结构**：账号选择器（搜索）+ 能力目录（按资源分组的 checkbox，带中文名/说明/过期）+
  变更摘要（新增/回收 N 项）→ 保存确认。
- **当前缺口**：保存前无确认、保存后不提示回收项 → 必修。

### 5.11 `/settings` 注册策略

- **Job**：决定谁能注册、初始密码策略。
- **结构**：分组表单（注册方式三选一 + 说明；初始密码有效期）+ 变更摘要 + 保存；脏态离开确认。

### 5.12 `/account` 我的账户

- **Job**：看自己的身份/能力/安全设置。
- **结构**：身份卡（名字/用户名/角色人话/加入时间）→ 能力清单（中文名 + 过期）→
  安全（改密/登出）→ 技术信息折叠。
- **删除**：`占位` 徽章、「后续版本开放」等半成品文案。

### 5.13 独立页

- `/login`、`/register`、`/change-password`、`/cli/authorize`、404：统一品牌壳，错误人话化
  （如 PKCE 错误 → 「授权链接不完整，请在终端重新运行 `hive auth login`」）。

## 6. 组件契约（新增收编件，全部基于官方件组合）

| 组件 | 契约 |
|---|---|
| `StatusBadge` | tone: `success｜warning｜danger｜neutral｜muted`；`status→{tone,label,description}` 单源映射 |
| `lib/format` | `formatDateTime`（分钟/秒可选）、`formatRelative`、`formatDuration`、`formatExpiry` |
| `CopyableId` | 默认打码（保留前 4 后 4）；点击复制；hover/focus 显示全文；失败 toast |
| `CopyButton` | 统一成功/失败文案；图标状态反馈 |
| `OneTimeSecretDialog` | 标题/说明/字段列表（mono）/「仅显示一次」Alert/复制/完成；5 套现有对话框合一 |
| `DangerConfirm` | 两级：可逆（影响面说明）、不可逆（键入资源标识）；补齐解禁/能力保存/登出/领凭证 |
| `ListPageLayout` | PageHeader + Toolbar + 内容 + Footer；内建桌面表格/移动卡片双分支与分页 |
| `Metric` | 值/单位/口径/上限/趋势/动作；骨架与错误同形 |
| `CapabilityGate` | `can(x)` 能力探测；无能力时渲染「权限不足」态（说明+申请路径），不做身份枚举 |
| `EmptyState` / `ErrorState` | 统一结构：标题/说明/主操作/技术详情折叠；错误分型 401/403/404/409/429/5xx/网络 |
| `PageFrame` | 统一页面骨架（§4） |

## 7. 数据可读化与术语字典

新增 `lib/terms.ts`（slug→中文名/说明/帮助链接），至少覆盖：
`serviceSlug`、`fqdn`、`frpc/frps`、`subdomain`、`targetHost/targetPort`、`TLS`、
`WebRTC/STUN/TURN/ICE`、`PKCE`、`scope`、`role`、`capability`、`ttl`、`E_*` 错误码、
`createdVia`、`audit type`。规则：

- 首屏只出现人话；技术标识在「技术详情」或可展开区。
- 所有可复制标识走 `CopyableId`；所有时间走 `lib/format`。
- 审计摘要由后端给（人话），前端不猜。

## 8. 状态矩阵与错误分型

- 每页必须显式实现五态；`ErrorState` 按 HTTP 状态分型：
  401→登录过期（归位登录）；403→能力不足（说明+申请）；404→对象不存在（返回列表）；
  409→冲突（原因+重试）；429→限流（倒计时）；5xx→服务暂不可用（重试+状态页）；
  网络→离线（重试+检查网络）。
- 骨架与内容同形；页面高度稳定；禁止无限骨架/静默失败。
- 成功回执：行内更新 + toast；一次性凭据用 `OneTimeSecretDialog`；批量操作给结果摘要。

## 9. 实时性

- 审计新事件、通道状态变化、通知：SSE `/api/events`（hive API 自身，鉴权同会话）；
  断线指数退避重连，降级 30s 轮询；页面标签「实时」指示器。
- 通道列表最近活跃时间秒级更新（SSE 推送或 15s 轮询兜底）。
- 不引入「手动刷新才可见」的主路径；刷新按钮降级为兜底。

## 10. 后端接口清单（= `hive-go-rewrite` 的 API 设计输入；契约可整体重设计）

> 前提（Owner 2026-11-11）：hive 未投入使用，服务端 greenfield 重写，API **按体验重设计**而非
> 「只增不改」。下表是本 change 对后端的要求，由 `hive-go-rewrite` 落成新契约（OpenAPI 单源 →
> 生成服务端接口/客户端/CLI 命令树）。所有端点：人话字段 + `technical` 子对象 + 统一错误体。

| 接口 | 用途 | 契约要点 |
|---|---|---|
| `GET /api/overview` | 工作台一屏聚合 | 身份/角色人话、配额、风险提醒、最近活动；一次返回 |
| `GET /api/audit`（增强） | 可读审计 | `actorName`/`targetLabel`/`summary`/`severity`；cursor + actor/type/时间过滤 |
| `GET /api/tunnels/:id/health` | 通道健康 | `lastSeenAt`/`connections`/`lastError`（无数据源则显式 null） |
| `GET /api/usage/daily?days=30` | 用量曲线 | 通道/域名/凭证按日计数；无数据源标注 |
| `GET /api/tokens`（增强） | 服务端分页 | `page/pageSize/total` + `lastUsedAt` |
| `GET /api/capabilities/catalog` | 能力字典 | slug→中文名/说明/套餐分组 |
| `PATCH /api/accounts/:id/role` | 改角色（admin） | 审计 fail-closed；角色白名单 |
| `GET /api/events`（SSE） | 实时事件 | session 鉴权；心跳；断线重连语义 |

## 11. 移动与可达性

- 断点：<768px 侧栏抽屉；<640px 主操作满宽（thumb-reach）。
- 列表统一卡片化；长表格只在桌面。
- 键盘：首 Tab 到「跳到主要内容」；对话框焦点陷阱与 Esc；危险确认默认焦点在取消。
- 对比度：正文 AA；状态色只用于图标/边框/底色时 ≥3:1；暗色原态优先验证。

## 12. 验收与指标

- 视觉：OpenDesign 方向评审 + 选定方向逐页对照；before/after 成对截图；UNCOVERED=0。
- 功能：`pnpm lint --deny-warnings`（10 条 agent-ui 规则）、`typecheck`、全量单测、E2E 全链路。
- 体验门（`ui-experience-gate`）：首屏 3 秒内回答「这是什么/我该做什么」；空态有主操作；
  错误有人话与动作；移动端零横向溢出。
- 数据：改动文件 → 页面/状态覆盖表全绿；无假数据；「待接入」显式登记。
