# Proposal: feat-hive-app-directory-external

## Why

Owner 2027-01-02 反馈（本轮 lane2）：

> 「我们自己 hive 的子应用不应该列出来吧。这里应该只提供外部的应用链接。比如 chat.fde2e.com，
> token-api.fde2e.com，应用目录主要是提供外部跳转链接，而不是提供路由到『管理应用』」
> 并要求：「我说的那些问题，要 lint 化、标准组件化」。

现状（origin/main `a07965a2`）：Hive 管理端 `/apps`（`routes/admin/apps-catalog-page.tsx`，AdminOnly「应用目录」）
列出全部 12 个内部/外部应用（Chat/TokenAPI/Dive/Bugsink/Skills/Magpie/模型管理/联系线索/交易/隧道/域名/WebRTC），
主按钮全是「管理应用」（打开 AppManageDialog：发布状态/灰度名单/授权）。内部 Hive 子应用与外部产品站点混在
同一目录里，Owner 打开「应用目录」看到的是内部管理列表而非外部跳转链接。

外部站点实测 HTTP 200（`chat.fde2e.com` / `token-api.fde2e.com` / `center.fde2e.com` / `omni.fde2e.com` /
`skills.fde2e.com`）；`dive`/`bugsink` 302 不算外部产品站点；`www.fde2e.com` 是官网。仓库已有标准入口件
`lib/app-entry.ts` + `routes/accounts/app-entry-action.tsx`（外链/路由/停止态解析）与 `lib/entry.ts`
（`chatOrigin()`/`centerOrigin()`/`hiveOrigin()`/`accountsOrigin()`）。

## What Changes

1. **外部应用注册表单源** — 新增 `apps/web/src/lib/app-directory.ts`：只收录 5 个外部产品站点
   （`chat` → `https://chat.fde2e.com`、`tokenapi` → `https://token-api.fde2e.com`、`center` →
   `https://center.fde2e.com`、`omni` → `https://omni.fde2e.com`、`skills` → `https://skills.fde2e.com`），
   每项含 `key/name/description/category/origin/externalUrl()`；`origin` 可由 `VITE_<KEY>_ORIGIN` 覆盖
   （chat 复用 `chatOrigin()`、center 复用 `centerOrigin()`）；`externalUrl()` 只返回 https 外部绝对地址
   （拒绝 http/相对路径/内部 `hive.*`/`account.*` 域/带凭据 URL），与 `safeExternalHref` 同口径；
   不收录任何内部 Hive 子应用（`INTERNAL_HIVE_APP_KEYS` 明列）。
2. **`/apps` 改为外部应用目录** — 重写 `routes/admin/apps-catalog-page.tsx`：数据来自本地单源（无
   `/api/admin/apps` 依赖、不发请求），只展示 5 张外部站点卡：`<AppIcon appKey />` + 名称 + 分类中文标签 +
   描述 + 主按钮「打开」= 外链 `<a href target="_blank" rel="noopener noreferrer">`（官方 Button +
   `nativeButton={false}`，触控 `max-md:h-11 pointer-coarse:h-11`）；**不再有「管理应用」按钮 / AppManageDialog /
   任何内部子应用**；本地注册表无加载态，全部外链非法时给引导空态（五态中加载/错误不适用，权限不足由路由
   AdminOnly 兜底）。
3. **应用管理迁 `/apps/manage`** — 新增 `routes/admin/apps-manage-page.tsx`，完整保留原 `/apps` 管理能力
   （`AdminAppsManagePage`：GET `/api/admin/apps`、发布状态切换（公开/内部/尝鲜/停服二次确认）、灰度名单、
   授权管理对话框、分类筛选、五态、`PageHeader title="应用管理"`）；`router.tsx` 加
   `{ path: "apps/manage", element: <AdminOnly><AdminAppsManagePage /></AdminOnly> }`。
   导航条目（`nav-items.ts`「应用」组「应用管理」adminOnly，url `/apps/manage`，icon 暂用 lucide
   `Settings2Icon` 或 `ShieldIcon`）与 `ROUTE_META["/apps/manage"] = { title: "应用管理", group: "应用" }`
   由主代理在合并 lane1 后补（`nav-items.ts` 为共享文件，本分支不改；页面经 `PageHeader` 注册标题「应用管理」，
   合并前顶栏标题已正确，面包屑分组由 `/apps` 前缀匹配得「应用」）。
4. **标准件** — 新增 `components/blocks/external-app-link.tsx`：`ExternalAppLink`（封装官方 Button 外链
   `target="_blank" rel="noopener noreferrer"` + 44px 触控 + `ariaLabel`）与 `AppDirectoryCard`（图标/名称/分类/
   描述/打开外链布局）；`/apps` 只用标准件渲染，不裸写 `<a target="_blank">`。
5. **测试** — `lib/app-directory.test.ts`（键集/外链只 https/不含内部 key/env 覆盖/污染 env 不产生死链）、
   `components/blocks/external-app-link.test.tsx`（target/rel/触控/图标/空 href 不渲染）、
   `routes/admin/apps-catalog-page.test.tsx`（5 张外部卡/无管理按钮/无内部应用/外链属性/env 覆盖/图标/触控）、
   `routes/admin/apps-manage-page.test.tsx`（原管理用例全量迁移：状态切换/停服确认/beta 名单/授权/回收/409/
   图标 12 卡/390/对话框 split/错误态）、`router.test.ts`（`/apps` 与 `/apps/manage` 路由）、
   `account-domains-pages.test.tsx`（管理页枚举映射改指 `AdminAppsManagePage`）。
6. **规格（lint 化需求）** — `openspec/changes/feat-hive-app-directory-external/specs/console-ux/spec.md`：
   ADDED「外部应用目录注册表与 `/apps` 外部跳转目录」；MODIFIED「管理端应用目录卡片应用图标」→ 迁为
   「应用管理（/apps/manage）卡片应用图标」保留全部既有管理场景；规格同时写明两条 lint 规则要求：
   `agent-ui/require-external-app-links`（`app-directory.ts` 的 origin 必须 `https://` 外部绝对地址、不得是
   `hive.*`/`account.*`/相对路径；`apps-catalog-page.tsx` 不得引用 `adminApps`/`AppManageDialog`/`管理应用`）与
   `agent-ui/external-link-rel`（应用目录卡片外链 `<a target="_blank">` 必须带 `rel` 含 `noopener`，或经
   `<AppDirectoryCard>`/`<ExternalAppLink>` 渲染）。**共享 lint 插件（`tools/lint/agent-ui-plugin.mjs`）与
   `vite.config.ts` 由并行 lane1（feat-hive-app-icon-tabs-standard）占用，本分支不改，由主代理合并后补规则**。
7. **证据** — `tools/screenshot-app-directory-external.mjs`：before=`origin/main`（12 张卡 + 管理应用按钮）/
   after=HEAD（`/apps` 5 张外部卡 + `/apps/manage` 12 张管理卡），1440/390 × dark/light；采样 `externalLinks`、
   `manageButtons`、`internalKeysPresent`、`overflow`、`pageErrors`；`gen-app-directory-external.mjs` 读
   manifest + 实跑门禁生成 `steps.json` → `apps-catalog/scripts/e2e-report-gen.mjs` → `report.html`
   （0 FAIL、UNCOVERED=0）→ 主仓 `.agents/reports/hive/hive-app-directory-external/`。

## Capabilities

### Modified Capabilities

- `console-ux`：ADDED 外部应用目录注册表与 `/apps` 外部跳转目录（5 个外部产品站点、外链标准件、无内部子应用/管理入口）；
  MODIFIED 原「管理端应用目录卡片应用图标」为 `/apps/manage` 应用管理（12 卡管理能力保留）；并写明两条 lint 规则要求。

## Impact

- Web 新增：`apps/web/src/lib/app-directory.ts`（+test）、`components/blocks/external-app-link.tsx`（+test）、
  `routes/admin/apps-manage-page.tsx`（+test）。
- Web 修改：`routes/admin/apps-catalog-page.tsx`（+test 重写）、`routes/admin/account-domains-pages.test.tsx`、
  `router.tsx`、`router.test.ts`。`nav-items.ts` 未改（共享文件：导航条目「应用管理」与 `ROUTE_META["/apps/manage"]`
  由主代理在合并 lane1 后补，见 tasks.md「合并后由主代理补」）。
- 工具：`tools/screenshot-app-directory-external.mjs`（新）。
- 规格：`openspec/changes/feat-hive-app-directory-external/**`（新）。
- 后端/接口/依赖：无变更（只读复用 `lib/entry.ts` 的 `chatOrigin`/`centerOrigin`）。

## Non-Goals

- 不改 `components/blocks/app-icon.tsx` / `page-tabs.tsx` / `app-sidebar.tsx` / `nav-items.ts`（导航条目与 appKey）
  / `tools/lint/agent-ui-plugin.mjs` / `vite.config.ts`（并行 lane1 占用，合并后由主代理统一补 lint 规则与导航条目）。
- 不改 accounts 侧 `routes/accounts/my-apps-page.tsx` / `lib/app-entry.ts`。
- 不改 `server/**`、`components/ui/*`、分页件；不新增依赖。
- 不合并 main、不部署生产、不上传 alpha。
