> **2026-11-14 盘点（见 `.agents/reports/hive/next-phase-2026-11-14/RESIDUALS.md`）**：
> 本 change 的共享件与页面已由 `hive-endpoint-unify` / `nav-ia` / `hive-app-integrations`
> 等后续交付覆盖，不再作为活跃工作线；真实残留仅 C3（通知中心接真实事件）与
> P6（Wave2 跨页统一）作为低优先级 UI polish。待 Owner 确认后归档，勿按旧任务清单重做。
>
> **2026-11-14 归档执行（Owner 指示收尾整理）**：以 `--skip-specs` 归档——
> spec 增量（console-ux 产品骨架等 ADDED）已被后续 `hive-console-redesign` 归档与在产 UI
> 覆盖，不再合并进正本；残 C3/P6 以本注 + RESIDUALS.md 为准（C3 与 SSE 一并由
> `hive-go-rewrite` I8 线承接）。

# Tasks: hive-console-ux-v2

> 分组按「先设计、再骨架、再逐页、后增强」推进；每项给出验收口径。实现前先完成 A 组（设计）。
> 纪律：shadcn 官方件；solid-glass vendor 零手改；before/after 成对截图；不得造假数据（缺口显式
> 「待接入」）；一切后端契约变更走 operations.ts + `spec:check`。

## A. 设计（OpenDesign 主导）

- [ ] A1 写 Design Brief（本 change design.md §2/§5/§10 为输入）：页面清单、每页 job、真实数据
      形态、约束（中文/暗色/teal/solid-glass/base-nova/1440+390）
      - 验收：brief 文档 + 逐页数据字段表；无假数据承诺
- [ ] A2 OpenDesign 出 3 套方向（同一信息集、不同 IA/布局语言），产出可交互 HTML 原型与预览链接
      - 验收：3 个预览 URL 可打开；均覆盖 工作台/通道/审计 三个代表页
- [ ] A3 评审选向：vision 子代理按「可读性/主次/密度/一致性/产品感」打分 + Owner 拍板
      - 验收：评审记录（分数+理由）；选定方向写入 design.md
- [ ] A4 Design Spec：选定方向逐页规格（分区/组件映射/文案/五态/移动）
      - 验收：每页一张规格卡；组件只引用现有 36 个收编件或明确新增的官方组合件

## B. 基础设施（共享契约）

- [ ] B1 `lib/format.ts`：`formatDateTime/formatRelative/formatDuration/formatExpiry`，替换 5 份
      `formatTime` 与 2 处内联格式
      - 验收：单测覆盖时区/边界；grep 无重复实现
- [ ] B2 `StatusBadge` + `lib/status.ts` 映射单源（success/warning/danger/neutral/muted）
      - 验收：6 处现有徽章替换；单测覆盖每个状态
- [ ] B3 `CopyButton` / `CopyableId`（打码 + 复制 + 失败兜底）
      - 验收：替换 7 份 `copyText`；单测覆盖复制失败
- [ ] B4 `OneTimeSecretDialog`（5 套一次性对话框合一）
      - 验收：frpc 配置/初始密码/创建账号/重置密码/令牌明文 5 处接入；「仅显示一次」断言
- [ ] B5 `DangerConfirm` 补齐覆盖面：解禁账户、整套能力保存、登出、领取 TURN 凭证
      - 验收：动作清单逐项有确认；可逆/不可逆分级正确
- [ ] B6 `ListPageLayout`：PageHeader + Toolbar + 内容 + Footer；桌面表格/移动卡片双分支 +
      `DataPagination` 单源（替换 3 套手搓分页）
      - 验收：domains/tunnels/tokens/subaccounts/users/invites 接入；移动零横向溢出
- [ ] B7 `ErrorState` 分型（401/403/404/409/429/5xx/网络）+ `EmptyState` 使用纪律 +
      ErrorBoundary
      - 验收：每类错误有单测渲染；无页内手拼 Empty/Alert
- [ ] B8 `CapabilityGate`（`can(x)` Provider 模式）与「权限不足」态
      - 验收：无能力时动作禁用/隐藏；403 文案正确；禁身份枚举分支

## C. IA 与壳层

- [ ] C1 导航分组重排 + 标题单源（侧栏/面包屑/h1 一致）+ 每项一句话说明
      - 验收：17 页标题对照表；旧 `/admin/*` 重定向保持
- [ ] C2 作用域上下文条（内容区提示当前作用域，可关闭）
      - 验收：切换作用域后内容区可见提示；不换页
- [ ] C3 通知中心接真实事件（SSE 或轮询）
      - 验收：有事件时角标；点击进审计对应事件

## D. 逐页重构

- [ ] D1 工作台 `/`：Cockpit（待办/风险 → 指标带 → 最近活动 → 快捷动作）；身份内部标识折叠
      - 验收：新账户空态为三步接入指南；无「待接入」占位块（移到 WebRTC）
- [ ] D2 域名 `/domains`：列表 + 详情 Sheet + 术语人话；危险确认保留
- [ ] D3 通道 `/tunnels`：状态摘要带 + 列表 + 详情 Sheet + 三步创建向导 + 错误分型
      - 验收：`E_UNAVAILABLE` 呈现原因+动作+技术详情
- [ ] D4 WebRTC `/webrtc`：配额人话化 + 凭证卡 + 接入指引（代码片折叠）
- [ ] D5 令牌 `/tokens`：列表 + 创建向导（作用域按资源分组）+ 详情 Sheet
- [ ] D6 审计 `/audit`：筛选 chips + 按天分组时间线 + 人话摘要 + 技术详情折叠
      - 验收：actorName/targetLabel/summary 来自后端；原始 id 不在一级视图
- [ ] D7 子账号 `/subaccounts`：列表 + 详情 Sheet + 能力变更摘要确认
- [ ] D8 账户管理 `/users`：MetricBand + 列表 + 列显隐 + 角色人话
- [ ] D9 邀请 `/invites`：列表 + 使用记录 Sheet + 吊销确认升级
- [ ] D10 能力分配 `/capabilities`：账号选择 + 能力目录（分组/说明/过期）+ 变更摘要确认
- [ ] D11 注册策略 `/settings`：分组表单 + 变更摘要 + 脏态离开确认
- [ ] D12 我的账户 `/account`：身份卡 + 能力清单 + 安全区；删除半成品文案
- [ ] D13 独立页（login/register/change-password/cli-authorize/404）：错误人话化 + 品牌壳一致性

## E. 后端增强（只增不改既有契约）

- [ ] E1 `GET /api/overview` 聚合端点
- [ ] E2 审计读面增强（`actorName/targetLabel/summary/severity` + cursor + actor/type 过滤）
- [ ] E3 `GET /api/tunnels/:id/health`（无数据源则显式 null）
- [ ] E4 `GET /api/usage/daily?days=30`
- [ ] E5 `/api/tokens` 服务端分页 + `lastUsedAt`
- [ ] E6 `GET /api/capabilities/catalog`（slug→中文名/说明/分组）
- [ ] E7 `PATCH /api/accounts/:id/role`（admin，审计 fail-closed）
- [ ] E8 `GET /api/events`（SSE，session 鉴权，心跳与重连）
- [ ] E9 以上全部过 `operations.ts` + `openapi/hive.openapi.json` 重生成 +
      `pnpm spec:check` + CLI `generate --check`
      - 验收：双门绿；44+新操作全部有 audience/scopes；契约测试覆盖

## F. 验证与交付

- [ ] F1 单测：每页五态 + 新共享件（format/status/copy/one-time/danger/list-layout/error/capability）
- [ ] F2 E2E：登录 → 工作台 → 创建通道（向导）→ 复制配置 → 审计可见 → 吊销（键入确认）
      → 令牌创建/校验/吊销 → 移动端 390 全页走查
- [ ] F3 before/after 审计：每个改动文件 → 页面/状态覆盖表；UNCOVERED=0（无视觉面三类登记）
- [ ] F4 `pnpm lint --deny-warnings` + `typecheck` + `build` 全绿
- [ ] F5 HTML 报告（`.agents/reports/hive/console-ux-v2/`）+ 公网链接 + E2E-REPORTS 索引
- [ ] F6 交叉复核：vision（视觉）+ reviewer（代码/交互），0 阻塞项后交付

## P. 打磨工单（Wave 0/polish；依据 FINDINGS.md 实测证据；Owner 2026-11-11 校准为 polish 定位）

> 文件边界互斥分组，可并行；每条要求 before/after 成对截图（1440+390）+ 绿门（lint/typecheck/test）。

- [x] P1 设计令牌层与共享件：语义色板（实算对比度）、`lib/status.ts` + `StatusBadge` 单源、
      三态模板（空/错/加载）、`lib/errors` 分型、PageHeader 层级、DataPagination 0 行不渲染
      - 验收：色板对比度表；共享件单测；Wave 2 采用清单
- [x] P2 令牌/邀请码/能力：创建令牌默认最小权限 + 作用域分组/预设 + 危险项警示；邀请码表格
      决策列（用量进度/相对时间/搜索）；预置能力改为可发现选择；能力保存变更摘要确认
      - 验收：默认值截图；回收语义确认流程截图
- [x] P3 账户/账户管理：`/account` 390 横向溢出修复（scrollWidth==390）、危险动作收进安全组、
      删除重复导航按钮、admin 能力自相矛盾修复、`/users` 行菜单危险分级 + 能力列语义 +
      作用域空操作处置（显式说明或隐藏）
      - 验收：390 scrollWidth 实测；行菜单分组截图；作用域两态对照
- [x] P4 审计/通道/域名：审计改事件流（id→技术详情、IP 语义、摘要列处置、admin 默认全站、
      时间快捷区间）；通道错误态整块替换（不渲染空表头、错误码折叠、术语统一）；域名空表
      不渲染分页、术语人话化
      - 验收：错误态截图（模拟 worker 不可用）；审计行摘要截图
- [x] P5 总览/登录/注册策略：总览上手路径（零值→引导，有数据→指标卡）、动作去重、删「待接入」
      占位；登录页产品语境 + 找回路径人话；设置页栅格/保存/脏态统一
      - 验收：新账户视角截图；设置页 dirty 态截图
- [ ] P6（Wave 2）跨页统一采用：StatusBadge/三态模板/错误分型/format/术语字典替换全站手搓块；
      表格「决策列」模式铺开；sticky 操作列视觉断裂修复；`/webrtc`、`/subaccounts` 打磨
      - 验收：重复块归零 grep 证据；UNCOVERED=0 审计表
- [ ] P7 OpenDesign 打磨方向评审：3 套方向原型 → vision 评审 + Owner 选向 → 落成 Design Spec
      - 验收：预览链接 + 选向记录

## W2. Wave 2 待办（复核与 Wave 1 收尾中登记的遗留，按价值排序）

- [ ] W2.1 共享件收编（代码复核 N5/N6）：`lib/format`（5 份 formatTime）、`CopyButton`（7 份 copyText）、
      `OneTimeSecretDialog`（5 套一次性对话框）、`ListPageLayout`、`ErrorState` 增加 block 变体
      （替换 `TunnelsErrorState`/`AuditErrorState` 页内手写）
- [ ] W2.2 能力门（B8 `CapabilityGate`，`can(x)` Provider 模式），替换 role/kind 分支；
      权限不足态统一
- [ ] W2.3 `/subaccounts`：配额进度（0/5）、空态单一 CTA、与账户页对齐
- [ ] W2.4 `/webrtc`：主从两栏（凭证 + 倒计时 + 配额 / 右侧使用说明），术语人话化
- [ ] W2.5 独立页壳一致性：`/register`、`/change-password`、`/cli/authorize`、404 与登录页同一语言
- [ ] W2.6 `/audit`：URL 状态（可分享/刷新还原）、事件概览条（近 24h/失败数/操作者）、
      与作用域并列的分段控件；后端 summary 字段接入
- [ ] W2.7 `/invites`：按批次分组折叠、与 `/capabilities` 同源能力选择器、复制邀请链接
- [ ] W2.8 `/users` 作用域控件锁为「全站（固定）」（顶栏不再显示可切换的「我的资产」）
- [ ] W2.9 实时性（E3/E8）：`/api/events` SSE + 审计/通道状态/通知；断线轮询兜底
- [ ] W2.10 后端安全默认（代码复核 N11）：`DEFAULT_TOKEN_SCOPES` 改「缺省只读」或 `scopes` 必填
      —— 纳入 Go 新契约（`hive-go-rewrite`），不在 Node 侧返工
- [ ] W2.11 React 19 `script tag` 告警清理（基线已存在，非本批回归）：主题 no-flash script 改用
      `template` 或移到 `index.html`
- [ ] W2.12 代码量收口：`DataPagination` 不可达分支、`errorMessage` 429 文案统一等小项

## 完成记录（2026-11-11）

- P1–P5 已交付并经两轮复核：代码复核 6.5→8.0（5 个阻塞项全部 PASS）、视觉复核 7.5（4 个阻塞项 PASS）；
  修复轮后新增 257 项前端测试与 40 项对比度断言，根 `pnpm test` 全绿。
- 生产已 web-only 部署（bundle `index-yhqYH1VY.js`，备份 `web.backup-w1-609244f`，容器未重启）；
  报告：`.agents/reports/hive/console-polish-wave1/report.html`。
- P7（OpenDesign 正式选向）未走 Owner 拍板流程：方向稿 `od-polish-design.html` 已产出并作为实现参考，
  剩余差异（teal 交互层、筛选 chips 计数、行内 ⋯ 替代粘性列）列入 W2。
- 待办：P6（W2.1–W2.12）与 SSE/后端接口（E1–E9）仍开放，本 change 保持 active。
