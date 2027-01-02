# Tasks: feat-hive-app-directory-external

## S. 规格

- [x] S1 事实盘点：origin/main `a07965a2` 的 `/apps` 12 张内部/外部应用卡 + 管理应用按钮（0 外链）；外部站点实测 HTTP 200：`chat.fde2e.com` / `token-api.fde2e.com` / `center.fde2e.com` / `omni.fde2e.com` / `skills.fde2e.com`（`dive`/`bugsink` 302 不算外部产品站点）；现有 `lib/app-entry.ts`/`lib/entry.ts`/`components/blocks/app-icon.tsx` 口径核对
- [x] S2 `openspec/changes/feat-hive-app-directory-external/{proposal.md,tasks.md,specs/console-ux/spec.md}`（ADDED：`/apps` 外部应用链接目录 / 外部应用注册表单源 / 外部应用外链标准件与 lint 要求 / 应用管理 `/apps/manage`；MODIFIED：管理端应用目录卡片应用图标 → `/apps/manage` 保留全部既有场景并写明两条 lint 规则要求）；`openspec validate feat-hive-app-directory-external --type change --strict` valid

## A. 外部应用注册表（标准件，单源）

- [x] A1 `apps/web/src/lib/app-directory.ts`：`EXTERNAL_APP_DIRECTORY` 5 个外部产品站点（chat → https://chat.fde2e.com、tokenapi → https://token-api.fde2e.com、center → https://center.fde2e.com、omni → https://omni.fde2e.com、skills → https://skills.fde2e.com），字段 `key/name/description/category/origin`；`origin` 可由 `VITE_<KEY>_ORIGIN` 覆盖（chat 复用 `chatOrigin()`、center 复用 `centerOrigin()`）；`externalUrl()` 只返回 https 外部绝对地址（拒绝 http/相对路径/内部 `hive.*`/`account.*` 域/带凭据 URL）；`INTERNAL_HIVE_APP_KEYS` 明列内部 Hive 子应用不收录；`APP_DIRECTORY_CATEGORY_LABEL` 中文映射
- [x] A2 `apps/web/src/lib/app-directory.test.ts`：键集固定 5 个；外链均 https 绝对地址；不含任何内部 key；名称/分类中文映射；env 覆盖；`safeExternalHref` 拒绝 http/javascript:/相对/内部域/凭据；污染 env 时 `externalUrl` 返回 null

## B. 标准件

- [x] B1 `apps/web/src/components/blocks/external-app-link.tsx`：`ExternalAppLink`（官方 Button + `nativeButton={false}` → `<a target="_blank" rel="noopener noreferrer">` + 44px 触控 + `ariaLabel`；`href` null 不渲染）与 `AppDirectoryCard`（AppIcon + 名称 + 分类 + 描述 + 打开外链；无管理入口）
- [x] B2 `apps/web/src/components/blocks/external-app-link.test.tsx`：外链 `href`/`target=_blank`/`rel=noopener noreferrer`/`max-md:h-11`/`pointer-coarse:h-11`/官方 Button data-slot；null 不渲染；图标在标题前 aria-hidden 与字形兜底；无管理按钮

## C. `/apps` 外部应用目录 + `/apps/manage` 应用管理

- [x] C1 `apps/web/src/routes/admin/apps-catalog-page.tsx` 重写：本地单源（零 `/api/admin/apps` 请求），只展示 5 张外部站点卡（AppDirectoryCard）；主按钮「打开」= 外链；无「管理应用」按钮/AppManageDialog/任何内部子应用；`PageHeader title="应用目录" meta="{n} 个外部应用"`；全部外链非法时空态引导；权限不足由 AdminOnly 兜底
- [x] C2 `apps/web/src/routes/admin/apps-manage-page.tsx` 新增：`AdminAppsManagePage` 完整承接原 `/apps` 管理能力（12 卡、发布状态切换、停服二次确认、灰度名单、授权开通/回收、409 可读、分类筛选、五态、`PageHeader title="应用管理"`、split 三段对话框）；分类筛选 Tabs 保留官方默认几何（不写 h-auto/flex-wrap；**合并 lane1 后由主代理统一换 `PageTabs`**）
- [x] C3 `apps/web/src/router.tsx`：加 `AdminAppsManagePage` lazy 与 `{ path: "apps/manage", element: <AdminOnly><AdminAppsManagePage /></AdminOnly> }`；`apps` 仍为 `/apps` 外部目录
- [x] C4 `apps/web/src/routes/admin/apps-catalog-page.test.tsx` 重写为外部目录断言（5 卡、无管理按钮/dialog、无内部 key、外链 target/rel/https、分类中文、图标、env 覆盖、非法 origin 隐藏、触控）
- [x] C5 `apps/web/src/routes/admin/apps-manage-page.test.tsx` 迁移原管理用例（stdout 中文映射 / 分类切页签 / 停服二次确认 / 状态 PATCH / beta 名单 POST+DELETE / 授权 POST+409 / 回收 DELETE / 组织回收 / 错误态 / 12 卡图标 img+svg / 390 触控 / split 对话框）；`account-domains-pages.test.tsx` 改指 `AdminAppsManagePage`
- [x] C6 `apps/web/src/router.test.ts`：`/apps` 与 `/apps/manage` 路由存在且 AdminOnly 包装

## D. 合并后由主代理补（共享文件本分支未动）

- [x] D1 `apps/web/src/components/blocks/nav-items.ts`（共享，lane1 占用）：「应用」组新增「应用管理」条目（`title: "应用管理"`、`url: "/apps/manage"`、`adminOnly: true`、`end: true`、icon 暂用 lucide `Settings2Icon` 或 `ShieldIcon`（**与 lane1 `require-app-nav-icon` 的 appKey 要求对表**，`/apps/manage` 非应用组已知应用路径，沿用 lucide）、keywords 如「应用 管理 发布状态 灰度 授权 apps manage」）；`ROUTE_META["/apps/manage"] = { title: "应用管理", group: "应用" }`；「应用目录」条目保持 `/apps`（keywords 可补「外部 链接 外部应用」）
- [x] D2 `tools/lint/agent-ui-plugin.mjs` + `vite.config.ts`（共享，lane1 占用）：补两条 error 规则并注册：
  - `agent-ui/require-external-app-links`：`apps/web/src/lib/app-directory.ts` 每个 `origin` 字面量/缺省 url 必须 `https://` 绝对地址，不得含 `hive.fde2e.com` / `account.fde2e.com` / `accounts.fde2e.com` / 相对路径（`/` 开头）；`apps/web/src/routes/admin/apps-catalog-page.tsx` 不得引用 `adminApps` / `AppManageDialog` / 文本「管理应用」
  - `agent-ui/external-link-rel`：业务页面 `<a target="_blank">` 必须带 `rel` 含 `noopener`（或经 `<AppDirectoryCard>` / `<ExternalAppLink>` 渲染；标准件自身豁免）
  - 配套 `scripts/lint-agent-ui-rules.test.mjs` 坏样例/好样例与 `openspec` 归档时的规则说明
- [x] D3 `apps/web/src/routes/admin/apps-manage-page.tsx`：合并 lane1 后把分类筛选 Tabs 换成 `PageTabs`（删官方 Tabs 直用与 `apps-manage-page.test.tsx` 中 Tabs 几何断言改为 PageTabs 断言），与 lane1「页面级筛选 Tabs」规范对齐

## T. 测试与门禁

- [x] T1 定向 vitest 6 文件 55 tests 全绿；全量 `pnpm --filter @fde2e-hive/web test` 139 文件 / 1662 tests 全绿
- [x] T2 负向验证：临时把 `external-app-link.tsx` 外链 `rel` 去掉后 `external-app-link.test.tsx` + `apps-catalog-page.test.tsx` 3 条断言变红（3 failed | 10 passed），恢复后全绿
- [x] T3 门禁：`tsc --noEmit` 0 错；改动文件 `vp lint --deny-warnings` 0 warnings / 0 errors；`pnpm audit:contrast` 40/40 PASS；`git diff --check` 0；openspec strict valid

## E. 证据与交付

- [x] E1 `tools/screenshot-app-directory-external.mjs`（before=origin/main `a07965a2` 临时 worktree `/private/tmp/hive-icon-tabs-before` / after=本分支；`/apps` 与 `/apps/manage` × 1440/390 × dark/light；mock 12 应用 fixture；采样 `externalLinks`/`manageButtons`/`internalKeysPresent`/`overflow`/`pageErrors`/icons；before 4 张（12 卡 + 12 管理按钮 + 0 外链）/ after 8 张（`/apps` 5 外部卡 5 外链 0 管理按钮 / `/apps/manage` 12 卡 12 管理按钮））
- [x] E2 `gen-app-directory-external.mjs`（报告目录内，脚本生成）读 manifest + 实跑全量 vitest/typecheck/vp lint/contrast/openspec strict/git diff --check → `steps.json` → `apps-catalog/scripts/e2e-report-gen.mjs` → `report.html`（0 FAIL、UNCOVERED=0、绑定最终 head）；产物主仓 `.agents/reports/hive/hive-app-directory-external/`
- [x] E3 显式路径 git add 提交推送 `origin feat/hive-app-directory-external`（trailer `🤖jixoai/fde2e-hive@tide73⌨️`）；before/after dev server（13793/13794）按 pid 回收，`lsof` 证无监听；PORT.md 登记并销账
- [x] 主代理合并 lane1 → rebase → 补 D1/D2/D3 → 独立复核 → PR → CI 绿 → squash merge main → `openspec archive feat-hive-app-directory-external`
