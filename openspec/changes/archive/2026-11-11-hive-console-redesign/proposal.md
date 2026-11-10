# Proposal: hive-console-redesign（控制台产品化 —— 以 Cloudflare 为标杆）

## Why

Owner 走查裁决（2026-11-10，逐字口径「hive 控制台当前只是『开发者原型』，远未达到专业产品
经理设计水准」）：控制台**功能都在，合起来不像产品**。根因不是某一页丑，而是五条结构性缺失：

1. **没有统一壳层**。登录后 `AuthedShell`（顶栏）与 `AdminLayout`（shadcn sidebar-07 侧栏）
   是两套互不相干的壳：`/`、`/domains`、`/tunnels`、`/webrtc` 走顶栏，`/admin/*` 走侧栏。
   同一个概念（如「域名」）在两套壳里各有一个入口、各写一份导航，正是 IA 病灶。
   证据：`apps/web/src/routes/authed-shell.tsx`（顶栏，`wide` 布尔切宽度）vs
   `apps/web/src/routes/admin/admin-layout.tsx`（SidebarProvider）；`router.tsx` 里
   `/admin/domains` 与 `/domains` 注册同一 `DomainsPage` 组件。
2. **没有作用域模型**。hive 的对象分「我自己」与「全站（admin）」两个视野，却把它编码成
   「用户页 / 管理页」两套 UI，而不是一个**作用域切换器**。用户永远在猜「我该去哪个页面
   管我的域名」。Cloudflare 用 account/zone selector 把这件事收敛成一个控件。
3. **材质完全没接**。产品家族统一材质基座是 solid-glass（`deeplethe/solid-glass`，MIT），
   omni/CU/Center 均已收编；**hive 零接入**。`apps/web/src/index.css` 仍是 shadcn init 的
   中性灰默认调色板，亮色打底、主钮纯黑、页面纯灰，与家族不是同一张脸。
   证据：`index.css` 头注释自述「shadcn base-nova 官方主题底座」；无 `vendor/` 目录。
4. **状态与引导缺失**。空态虽有几处（`Empty`），但**加载/错误/权限不足/成功回执不成体系**；
   开发者口吻泄漏进产品面：账户页邮箱挂着 `占位` 徽章、子账号卡片写「将在后续版本开放」、
   `createdVia` 英文枚举直出、能力名以裸 slug 展示、`我的 WebRTC` 这种开发命名法。
   证据：`account-page.tsx:183`（`Badge variant="outline"` + 文案「占位」）、
   E2E 截图 `.agents/reports/hive/accounts-registration/img/S13-1280.png`（账户中心，
   「占位」徽章、子账号卡片「后续版本」）。
5. **危险操作无护栏、无产品级确认形态**。禁用账号、重置初始密码、吊销通道、释放域名
   都是不可逆或高后果动作，却只是 `AlertDialog` 一句话确认，无 type-to-confirm、无
   「影响面 + 不可撤销」的强语义。证据：`tunnels-page.tsx:624`（RevokeTunnelDialog）、
   `domains-page.tsx:562`（ReleaseDomainDialog）、`accounts-page.tsx:805`（BanAccountDialog）。

配套缺失（同一病根）：无品牌 favicon 与 `theme-color`（E2E 每次加载报 404
`/favicon.ico`，见 `.agents/reports/hive/accounts-registration/console-errors.json`）；
无键盘快捷（命令面板）；无系统性移动断点（390 靠各页手写 `sticky` 列）；
无审计日志与 API 令牌这两块 Cloudflare 级控制台的**必备面**（hive 后端当前无对应端点）。

## What Changes

以 **Cloudflare Dashboard / wrangler 的产品化经验**为标杆，把 hive 控制台从「开发者原型」
重做成家族统一材质的专业控制台。本 change **只产规格、不写实现**（实现另行派发）。

1. **收编 solid-glass 材质**（硬要求）：`apps/web/src/vendor/` 落**字节级快照**（源＝
   `fde2e-bu-v1/apps/extension/src/ui/vendor/solid-glass.css`，＋`LICENSE.solid-glass`＋
   `PROVENANCE.solid-glass.md`），`apps/web/src/glass.css` 作**适配层**（CJK 字体栈、品牌
   teal 阶、语义族、层叠阶、性能收窄），vendor 目录**零手改**（含 lint ignore 已覆盖）。
   暗色为**设计原态**，亮色为「日光」变体。品牌锚＝teal（vendor 同值），主钮＝墨面（vendor
   `--primary` 原样），teal 只承担 BrandMark/选中/焦点环/图标/进度等强调位。
2. **统一全局壳层**：一套 shadcn sidebar 壳服务所有登录页；顶栏含**作用域切换器**
   （「我的资产」/「全站」，全站仅 admin）、命令面板（⌘K）、通知、账户菜单。
   用户页与管理页收编为同一壳内的不同作用域/分组，消除双壳双入口。
3. **重做 IA 与页面**：总览、域名、通道、WebRTC/TURN、子账号、API 令牌、审计日志、
   我的账户、账户管理、邀请码、能力、注册策略。每页给**布局规格**（分区 + shadcn 官方件
   映射 + solid-glass 材质类）与**状态矩阵**（加载/空/错误/权限不足/成功）。
4. **交互规格**：危险操作确认形态（type-to-confirm ↔ 对话框的分级规则）、表格行为
   （排序/筛选/分页/行操作；批量标为 future，因后端无批量端点）、表单校验与错误呈现、
   键盘可达与 focus 管理、390 移动断点布局。
5. **文案语汇**：按钮/空态/错误/帮助的中文产品级措辞表，清除开发者口吻与英文枚举泄漏。
6. **补齐两块必备面（含最小后端契约）**：`audit-log` 与 `api-tokens`（Owner 裁决纳入）。
   hive 已有审计写入口（accounts/tenant-domains/tunnel-channels/webrtc 等 spec 均规定落审计），
   但**无读取面**；API 令牌为**全新能力**。本 change 定义其最小可测契约（见 specs/ 下两个
   delta），供 UI 消费；实现与安全评审另派独立工作流。

## Impact

- 影响规格：`console-ux`（新增）、`audit-log`（新增）、`api-tokens`（新增，读面/生命周期面）。
- 影响代码（实现阶段，非本 change）：`apps/web/src/**`（壳层/页面/令牌/材质收编）、
  `apps/api/src/http/routes/**`（audit、tokens 两个新路由组）、`apps/web/index.html`（favicon/
  theme-color）。实现须过根 `pnpm lint --deny-warnings`（10 条 agent-ui 规则零违规，禁 disable 绕）。
- 不影响：既有 spec 的**后端** Requirement（本 change 只在其上追加读取面与 UI 面）；
  价格永不入 schema 的纪律不变（能力/令牌页只做计量与作用域，不出现价格）。
- 关联：`openspec/specs/tunnel-ui`、`webrtc-turn-selfservice`（含「我的 WebRTC 页面」UI 要求）
  的 UI 表述将被本 change 的 `console-ux` 收编归一；archived 变更不改，实现阶段以其为
  MODIFIED 目标（见 design.md §7 迁移注记）。
- 交付物：本 change 的 `proposal/design/tasks + 3 个 spec delta`；实现阶段产出
  **before/after 成对截图**（1280/390 × 亮/暗）与修复后的 E2E 报告。
