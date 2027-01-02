# console-ux Specification (delta: feat-hive-pagination-footer)

## ADDED Requirements

### Requirement: 标准分页页脚 PaginationFooter

列表分页 SHALL 统一为沉浸式壳层页脚 `PaginationFooter`（导出 `components/blocks/data-pagination.tsx`，底层复用
`PageFooter`，MUST NOT 新建第二套底部条样式）。`PaginationFooter` MUST 仅在 `total > 0` 时渲染并注册页脚；
0 行空态 MUST NOT 渲染页脚、占位或预留底部安全区。桌面（≥md）MUST 单行：左＝范围计数（`aria-live="polite"`）、
右＝可选每页大小官方 `Select` + 官方 `Pagination` 页码窗口（真实 `hrefFor` 链接）+ 上一页/下一页官方 `Button`。

#### Scenario: 0 行不渲染且不注册页脚

- **WHEN** 渲染 `<PaginationFooter total={0} ... />` 于 `PageChromeProvider` 内
- **THEN** DOM 无 `[data-slot="page-footer"]`/`[data-slot="app-footer"]`、无范围计数与上一页/下一页，页面不预留底部安全区

#### Scenario: 桌面单行完整控件与真实链接

- **WHEN** 1440 宽度挂载 `total=100, page=1, pageSize=20` 的 `PaginationFooter`（带 `onPageSizeChange`）
- **THEN** 页脚经 portal 渲染在 `[data-slot="app-footer"]` 内的 `[data-slot="pagination-footer"]`；左侧显示 `第 1–20 条，共 100 条`（`aria-live="polite"`）；右侧含 `aria-label="每页条数"` 的官方 `Select`、`nav[aria-label="分页"]` 内的页码链接（`第 2 页` 为 `<a>`，`href` 为 `hrefFor` 返回值，左键点击调用 `onPageChange` 而非整页跳转）与真实 `disabled` 的上一页/下一页

#### Scenario: 进场沿用 PageFooter 与 reduced-motion

- **WHEN** 挂载 `PaginationFooter` 且系统启用 `prefers-reduced-motion: reduce`
- **THEN** 页脚元素 `[data-slot="page-footer"]` 带 `data-motion="reduced"` 且无 `animate-in`/`slide-in-from-bottom-2` 类；未启用时带 `slide-in-from-bottom-2` 进场类

### Requirement: 窄屏分页页脚紧凑单行

窄屏（<md）`PaginationFooter` MUST 为紧凑单行：保留范围计数（或页数/总数）与上一页/下一页，前后按钮触控尺寸
MUST ≥44px（`max-md:size-11 pointer-coarse:size-11`），每页 `Select` 与数字页码窗口 MUST 隐藏；
页面 MUST NOT 横向溢出、MUST NOT 出现双层 footer。

#### Scenario: 窄屏紧凑单行与 44px 触控

- **WHEN** 390 宽度渲染同一 `PaginationFooter`
- **THEN** 每页 `Select` 包装层与数字页码窗口带 `hidden md:flex`（窄屏隐藏）；上一页/下一页仍可见且带 `max-md:size-11 pointer-coarse:size-11`；范围计数保留；页脚不产生横向溢出且只有一层 `[data-slot="app-footer"]`

### Requirement: 分页页脚的无总数数据契约

数据契约无全局总数（`total` 不表示全局总数或仅 limit/offset）时，调用方 MUST 以 `pageCount`/`hasNext`/`rangeLabel`
映射既有语义，MUST NOT 改后端或编造全局总数；`onPageSizeChange` 缺省时 MUST NOT 渲染每页 `Select`。

#### Scenario: 无全局总数契约保留既有语义

- **WHEN** 订单列表以 `total=本页条数`、`pageCount`、`hasNext`、`rangeLabel` 渲染 `PaginationFooter`（无 `onPageSizeChange`）
- **THEN** 范围文案保留 `第 a–b 条（本页）`；`hasNext=true` 时下一页可用、末页禁用；数字页码窗口与真实链接仍按 `pageCount` 渲染；页脚无每页 `Select`；不伪造全局总数

### Requirement: 分页页脚经壳层渲染与安全区

`PaginationFooter` MUST 经 `PageFooter` 注册进壳层 `<footer data-slot="app-footer">`（`sticky bottom-0` +
`glass-panel` + `h-(--footer-panel-height)`），内容区底部安全区随 `--footer-height` 单源生效；无 Provider 时原位降级。
SaveBar 与分页不共存：同页同时出现按 `PageFooter` 既有注册顺序以「后注册者为准」，本轮不新增仲裁机制。

#### Scenario: 壳层 footer 与底部安全区

- **WHEN** 在 `AppShell` 内挂载 `PaginationFooter`（含 390 视口）并滚动
- **THEN** `<main data-has-footer="true">`、`<footer data-slot="app-footer">` 为 `sticky bottom-0` + `glass-panel` + `h-(--footer-panel-height)`，`PaginationFooter` 位于 `[data-slot="page-footer-slot"]` 且贴底覆盖内容；内容区 `.app-content-safe` 的 `padding-bottom` 为 `--footer-height` + `--content-inset`（`glass.css` 单源）

#### Scenario: SaveBar 与分页同时出现的注册顺序

- **WHEN** 同页同时挂载 `SaveBar` 与 `PaginationFooter`（当前无此页面，仅未来场景）
- **THEN** 按 `PageFooter` 既有注册顺序以后注册者为准，只渲染一个页脚；本轮不新增仲裁机制

### Requirement: DataPagination 页面迁至标准分页页脚

9 个 `DataPagination` 页面 SHALL 改为页面内挂 `PaginationFooter`，MUST NOT 保留内联分页（`ListPageLayout` 的
`footer` 插槽与卡片/页签内 `DataPagination`）；保留 `ListPageLayout` 其余结构与 `isEmpty` 时隐藏；页签未激活面板
随卸载注销页脚。`/domains` 同页两张列表 MUST 同一时刻只挂活动列表的一个 `PaginationFooter`（单层页脚）。

#### Scenario: 9 个 DataPagination 页面无内联分页残留

- **WHEN** 打开 `/tunnels`、`/sms`（记录页签）、`/mailboxes`、`/org-requests`、`/oauth-clients`、`/apps/points`、`/apps/skills` 目录、`/apps/skills?view=activity`、`/domains` 且列表有数据
- **THEN** 分页控件位于 `[data-slot="app-footer"]` 内的 `[data-slot="pagination-footer"]`，页面内容区无 `[data-slot="list-page-footer"]` 与内联分页；切换页签后旧面板卸载，页脚只反映当前活动页签

#### Scenario: 域名工作台同页双列表单层页脚

- **WHEN** `/domains` 同时渲染域名列表与解析记录面板（均有数据）
- **THEN** 同一时刻只存在一个 `[data-slot="app-footer"]` 内的 `PaginationFooter`；指针/焦点进入哪个列表卡片，页脚即切换为该列表的分页（翻页请求携带对应列表的 page/pageSize）

### Requirement: 手写分页页面迁至标准分页页脚

8 处手写分页页面 SHALL 改为 `PaginationFooter`，MUST NOT 保留手写分页按钮组或内联分页条：`/users`、
`/agent-attachments`（管理面与自助面）、`/audit`、`/contact`、`/pay/orders`、`/pay/system`（交易审计）、
`/invite-registrations`。保留各自分页 state/URL 同步/筛选重置逻辑与每页大小选择器；`/agent-attachments`
1 页也显示范围计数、0 行不显示；`/contact` 全高工作区高度 MUST 扣 `--footer-height` 避让页脚；
`/agent-quick-access` 的「返回上一页」非分页，不动。

#### Scenario: 手写分页全部迁移

- **WHEN** 打开 `/users`、`/agent-attachments`（admin 与自助）、`/audit`、`/contact`、`/pay/orders`、`/pay/system`（pay:admin 有交易审计）、`/invite-registrations` 且列表有数据
- **THEN** 页面不再存在手写「上一页/下一页」按钮组或 `第 x / y 页` 内联条；分页控件全部来自 `PaginationFooter` 并进壳层页脚；翻页请求参数、URL 同步与筛选重置行为不变

#### Scenario: AI 员工挂靠 1 页也显示范围计数

- **WHEN** `/agent-attachments` 返回 11 条挂靠（`total=11`，`pageSize=20`）
- **THEN** 壳层页脚显示 `第 1–11 条，共 11 条`，上一页/下一页禁用；返回 0 条时无页脚、无范围计数
