# Proposal: feat-hive-pagination-footer

## Why

Owner 2027-01-02 两条指令：

1. 「分页翻页的，你觉得要不要也做成标准 Footer」；
2. 「AI 员工挂靠这个页面没有翻页？」。

裁定：**要**——列表分页统一为沉浸式标准 Footer（壳层按需 footer），并覆盖 AI 员工挂靠页。

现状（`origin/main` `ab7aa2a8` 核对；分支基点）：

- `components/blocks/data-pagination.tsx` 的 `DataPagination` 已是标准分页件（范围计数 + 每页大小官方 `Select` +
  官方 `Pagination` 页码窗口 + 真实 `hrefFor` 链接），但**内联在页面内容底部**（`ListPageLayout` 的 `footer` 或卡片内），
  长列表要滚到底才能翻页；9 个页面使用它：`admin/mailboxes`、`admin/oidc-clients`、`admin/org-creation-requests`、
  `apps/points-manage`、`apps/skills/catalog`、`apps/skills/activity`、`domains`、`sms`、`tunnels`。
- 另有 8 处手写分页：`admin/accounts-page.tsx`（第 x/y 页 + 图标按钮）、`admin/agent-attachments-page.tsx` 与
  `agent-attachments-page.tsx`（`total > 20` 才出现「上一页/第 x/y 页/下一页」，11 条时完全看不到）、
  `audit-page.tsx`、`contact-page.tsx`（`ContactListPagination`）、`pay/orders-page.tsx`（仅「第 x 页」）、
  `pay/system-page.tsx`（交易审计列表）、`admin/invite-registrations-page.tsx`（首页/末页 + 当前页）。
  `agent-quick-access-page.tsx` 的「返回上一页」不是分页，不动。
- 壳层已有 `PageFooter`（按需沉浸式页脚：sticky bottom、glass-panel、portal 进
  `[data-slot="page-footer-slot"]`、内容区 padding 安全区、`--footer-panel-height` 56/68），`SaveBar` 复用同一机制
  （`components/blocks/page-footer.tsx`）；`page-chrome.tsx` 的 `registerFooter` 为「后注册者为准」。

## What Changes

1. **`PaginationFooter`（`components/blocks/data-pagination.tsx` 同文件导出）**：
   - 底层复用 `PageFooter`（portal 到壳层 `[data-slot="app-footer"]`，无 Provider 时原位降级；沿用
     `slide-in-from-bottom-2` 进场与 reduced-motion 门控），不新建第二套底部条样式；
   - **仅在 `total > 0` 时渲染**并注册页脚：0 行空态不渲染、不占位、不留底部安全区（与现口径一致）；
   - 桌面（≥md）：左＝范围计数（`第 a–b 条，共 n 条`，`aria-live="polite"`），右＝每页大小（官方 `Select`，
     `aria-label="每页条数"`，仅在提供 `onPageSizeChange` 时出现）+ 页码窗口（官方 `Pagination`/`PaginationLink`，
     真实 `hrefFor` 链接，左键点击拦截为客户端切换）+ 上一页/下一页（官方 `Button`，真实 `disabled`）；
   - 窄屏（<md）：紧凑单行——左范围计数 + 右上一页/下一页（`max-md:size-11 pointer-coarse:size-11`，触控 ≥44px），
     隐藏每页 `Select` 与数字页码窗口；不横向溢出、不出现双层 footer；
   - 支持无全局总数的数据契约（`pageCount`/`hasNext`/`rangeLabel` 覆盖）：`/pay/orders` 的 limit/offset 语义
     （`第 a–b 条（本页）`、`hasNext` 决定下一页可用性）与固定每页大小（不传 `onPageSizeChange`）得以保留；
   - 与 `SaveBar` 不共存：若未来同页同时出现，按 `PageFooter` 注册顺序「后注册者为准」（本轮不新增仲裁机制）。
2. **迁移 9 个 `DataPagination` 页面**：把 `ListPageLayout` 的 `footer={<DataPagination/>}` 改为页面内挂
   `<PaginationFooter/>`（保留 `ListPageLayout` 其余结构；`isEmpty` 时不渲染）；卡片/页签内的 `DataPagination`
   同样替换为 `PaginationFooter`（页签未激活时随面板卸载自动注销）。
   - `/domains` 同页两张列表（域名列表 + 解析记录）：同一时刻只挂「活动列表」的 `PaginationFooter`
     （指针/焦点进入哪个列表卡片即切换；无选中域名时回落域名列表），保证单层页脚。
3. **迁移 8 处手写分页**：`admin/accounts`、`admin/agent-attachments`、`agent-attachments`（自助面）、`audit`、
   `contact`、`pay/orders`、`pay/system`（交易审计）、`admin/invite-registrations` 全部改为 `PaginationFooter`；
   保留各自分页 state、URL 同步与筛选重置逻辑；有每页大小选择的页面保留选择器；删除手写按钮与分页条 DOM。
   - `agent-attachments`（admin + 自助）：1 页也显示范围计数（如 11 条时可见），0 行不显示。
   - `/contact` 全高工作区高度扣 `--footer-height`（安全区由壳层单源），避免页脚覆盖列表末行或产生多余页面滚动。
4. **规格**：`openspec/changes/feat-hive-pagination-footer/specs/console-ux/spec.md`（ADDED「标准分页页脚
   PaginationFooter」与「列表分页统一迁移至标准页脚」）。
5. **测试**：
   - 新增 `components/blocks/pagination-footer.test.tsx`：`total=0` 不渲染不注册；桌面完整（范围/Select/页码窗口/
     前后按钮）；窄屏隐藏 Select 与数字页码窗口、前后按钮 44px 类；真实 `hrefFor` 链接与左键拦截；无总数契约
     覆盖（pageCount/hasNext/rangeLabel）；provider 下 portal 进 `app-footer`；`--footer-height` 安全区 CSS 单源；
   - `app-shell.test.tsx`：`PaginationFooter` 经壳层页脚渲染（sticky bottom-0 + glass-panel + `data-has-footer` +
     `--footer-panel-height`）与 <1024 场景；
   - 受影响页面测试（9 个 DataPagination 页面 + 8 个手写分页页面）适配与断言补充，每条断言写明失败条件。
6. **证据**：`tools/screenshot-pagination-footer.mjs`（before=`origin/main` @ `ab7aa2a8` / after=本分支 `868d213e`；before/after 均按各自提交重采；mock API
   确定性 fixture；1440/390 × dark/light；代表页面：`tunnels`、`domains`、`audit`、`/users`（admin/accounts）、
   `/agent-attachments`（admin）、`/pay/orders`；采样 footer sticky/位置/高度、页脚内按钮 44px、无横向溢出、
   pageErrors、页码链接）→ 主仓 `.agents/reports/hive/hive-pagination-footer/`（before/after、manifest 含
   head/base/setBinding/cleanWorktree 与 PNG mtime 对表、`gen-pagination-footer.mjs` 生成 `steps.json`/`report.html`，
   PASS 0 FAIL、UNCOVERED=0、证据绑定最终 head）。
7. **URL 分页契约（审查修复补强）**：所有迁移页的 `page`/`pageSize` 以 URL 为单一真相（默认值不写 URL）；
   页签/频道/域名/搜索等影响列表内容的维度同样可 URL 还原（`apps/points` 的 `tab`、`sms` 的 `groupId`/`tab`、
   `domains` 的 `channelId`/`domain`/`keyword`）；`PaginationFooter` 缺省 `hrefFor` 时降级按钮形态（不渲染假链接）；
   错误态卸载页脚；`busy` 时数字页码也禁用；窄屏阅读态（`/contact` <640 已选中）页脚整件不渲染/不注册。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `console-ux`：列表分页统一为沉浸式壳层标准 `PaginationFooter`，并覆盖 AI 员工挂靠页与全部既有手写分页页面。

## Impact

- Web（实现）：`apps/web/src/components/blocks/data-pagination.tsx`、`components/blocks/page-footer.tsx`（注释说明
  SaveBar 与分页后注册者为准）、`components/blocks/list-page-layout.tsx`（注释更新）、`apps/web/src/lib/list-params.ts`
  （新增 `useUrlPagination`）、`apps/web/src/routes/apps/points/points-hooks.ts`（翻页保留上页数据）、9 个 `DataPagination` 页面（`tunnels-page.tsx`、`domains-page.tsx`、`sms-page.tsx`、
  `admin/mailboxes-page.tsx`、`admin/org-creation-requests-page.tsx`、`admin/oidc-clients-page.tsx`、
  `apps/points-manage-page.tsx`、`apps/skills/skills-catalog.tsx`、`apps/skills/skills-activity.tsx`）、8 个手写分页
  页面（`admin/accounts-page.tsx`、`admin/agent-attachments-page.tsx`、`agent-attachments-page.tsx`、`audit-page.tsx`、
  `contact-page.tsx`、`pay/orders-page.tsx`、`pay/system-page.tsx`、`admin/invite-registrations-page.tsx`）。
- Web（测试）：新增 `components/blocks/pagination-footer.test.tsx`；更新 `app-shell.test.tsx` 与受影响页面测试
  （`tunnels`、`domains`、`sms`、`mailboxes`、`org-creation-requests`、`oidc-clients`、`points-manage`、`skills-app`、
  `accounts-page`、`agent-attachments-page`、`audit-page`、`contact-page`、`pay-orders`、`pay-notifications-system`、
  `invite-registrations-page`）；每个迁移页测试补壳层 `app-footer`/`pagination-footer` 结构断言、URL 直达/筛选重置/错误态断言；
  `contact-page.test.tsx` 补 390 窄屏阅读态无页脚 / 列表态有页脚用例。
- 工具/证据：`tools/screenshot-pagination-footer.mjs`（新）、主仓 `.agents/reports/hive/hive-pagination-footer/**`。
- 规格：`openspec/changes/feat-hive-pagination-footer/specs/console-ux/spec.md`。
- 后端/接口：无变更（不改总数字段/分页接口）。
- 不改：`apps/web/src/routes/admin/apps-catalog-page.tsx`（并行 icons lane）、`components/ui/dialog.tsx`、
  `components/blocks/steps.tsx`、`routes/tokens-page.tsx`、`server/**`。

## Non-Goals

- 不合并 main、不部署、不上传 alpha（由主代理承接复核/合并/部署）。
- 不改任何后端接口、权限模型或列表排序/筛选契约；不给无 `total` 的订单接口编造全局总数。
- 不改 `Steps` 组件、Dialog 组件、tokens 页与 apps-catalog 页。
- 不新增分页与 SaveBar 同页共存的仲裁机制（按既有后注册者为准）。
