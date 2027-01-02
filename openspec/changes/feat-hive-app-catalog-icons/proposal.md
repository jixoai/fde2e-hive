# Proposal: feat-hive-app-catalog-icons

## Why

Owner 2027-01-02 原话：「应用目录这个页面应该显示 icon。」

现状（origin/main `1874e4ae`，生产实测）：`/apps`（`routes/admin/apps-catalog-page.tsx`，AdminOnly「应用目录」）
12 张应用卡（chat / tokenapi / dive / bugsink / skills / magpie / models / contact / tunnels / domains / webrtc / pay，
来自 `0042_app_catalog.sql` 与 `0047_pay.sql`）**0 个图标** —— 卡片只有标题/状态徽章/分类与可见范围/描述/能力计数。
同仓已有标准图标件 `components/blocks/app-icon.tsx`（官方图标库母图 `{centerOrigin}/icons/{appKey}/{size}.png`，
未收录或加载失败回退 lucide 单色字形，装饰性 `aria-hidden`，40px `glass-control` tile），
并已在 accounts 首页、我的应用、应用中心、OIDC 同意页使用，应用目录是唯一漏接的卡片页。

## What Changes

1. **页面卡片补图标** — `apps/web/src/routes/admin/apps-catalog-page.tsx`：卡片头部改为
   `AppIcon appKey={app.key}` 位于标题前（与状态徽章同行，标题 `min-w-0 flex-1 break-words` 可收缩、390 不溢出）；
   `CardTitle` 文本、分类/可见范围、描述、能力计数、管理按钮全部保留；不手写 svg/渐变块、不新增依赖、不改后端与 API 类型。
2. **图标映射核对** — 12 张卡的 key 逐个核对 `lib/app-icon.ts`：`ICON_LIBRARY_KEYS` 已含
   `chat / tokenapi / dive / skills`（上游母图实测 200），其余 8 个 key（bugsink / magpie / models / contact /
   tunnels / domains / webrtc / pay）`APP_GLYPHS` 已全部有 lucide 字形兜底；不发明新图标库 key、无需新增映射。
3. **测试** — `apps-catalog-page.test.tsx`：12 张卡每张 `[data-slot="app-icon"]` 且计数与卡片一致、图标位于标题前；
   已收录 key 渲染 `<img src={centerOrigin}/icons/{key}/64.png>`、未收录 key 渲染 `svg` 无 `img`；
   负向验证：删去组件即红（2 条新增断言失败）。
4. **规格** — `openspec/changes/feat-hive-app-catalog-icons/specs/console-ux/spec.md` ADDED「管理端应用目录卡片应用图标」。
5. **证据** — `tools/screenshot-app-catalog-icons.mjs`：同一个 `/apps` 页面（mock API 12 张卡）在 origin/main 与本分支各自起
   dev server 截图采样：1440/390 × dark/light，采样每卡 `appIconCount`/`img`/字形数、横向溢出、pageErrors；
   before 采样应记录 0 图标、after 12 图标（4 img + 8 字形）。
   → 主仓 `.agents/reports/hive/hive-app-catalog-icons/`：manifest（head/base/setBinding/cleanWorktree + PNG mtime 对表）、
   `gen-app-catalog-icons.mjs` 生成 `steps.json` → `apps-catalog/scripts/e2e-report-gen.mjs` 生成 `report.html`（PASS 0 FAIL、UNCOVERED=0）。

## Capabilities

### Modified Capabilities

- `console-ux`：管理端应用目录 `/apps` 卡片头部呈现官方应用图标（`AppIcon`），已收录 key 走图标库母图、未收录走 lucide 单色字形。

## Impact

- Web：`apps/web/src/routes/admin/apps-catalog-page.tsx`、`apps/web/src/routes/admin/apps-catalog-page.test.tsx`。
- 工具：`tools/screenshot-app-catalog-icons.mjs`（新）。
- 规格：`openspec/changes/feat-hive-app-catalog-icons/**`（新）。
- 后端/接口/依赖：无变更。

## Non-Goals

- 不改 `data-pagination.tsx`、`page-footer.tsx`、`routes/**` 其它页面、`server/**`（并行 pagination lane 在改分页）。
- 不新增图标母图、不改图标库 `ICON_LIBRARY_KEYS` 内容、不手写自绘图标或渐变块。
- 不修改 `components/blocks/app-icon.tsx` 组件本体与样式体系。
- 不合并 main、不部署生产、不上传 alpha。
