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
