# console-ux Specification (delta: feat-hive-app-catalog-icons)

## ADDED Requirements

### Requirement: 管理端应用目录卡片应用图标

Hive 管理端应用目录 `/apps`（`routes/admin/apps-catalog-page.tsx`）的每张应用卡头部 MUST 在应用名称前呈现应用图标，
经统一组件 `components/blocks/app-icon.tsx` 的 `AppIcon appKey={app.key}` 渲染（装饰性 `aria-hidden`，不阻塞标题文本）；
已收录官方图标库母图的 key MUST 渲染 `<img src="{centerOrigin}/icons/{appKey}/{size}.png">`，未收录 key 与加载失败 MUST 回退
lucide 单色字形 tile。卡片 MUST 保留 `CardTitle` 名称、状态徽章、分类与可见范围、描述、能力计数与管理按钮；
图标与标题同行时标题 MUST 可收缩换行，390 窄屏 MUST 无横向溢出。页面 MUST NOT 手写仿制图标（自绘 svg/渐变块）。

#### Scenario: 12 张卡全部带图标且计数一致

- **WHEN** internal admin 打开 `/apps` 且 API 返回 12 条应用（chat / tokenapi / dive / bugsink / skills / magpie / models / contact / tunnels / domains / webrtc / pay）
- **THEN** 每张 `[data-slot="card"]` 的 `card-header` 内各有一个 `[data-slot="app-icon"]`（总数与卡片数一致 = 12），位于 `card-title` 之前，`aria-hidden="true"`；标题、状态徽章、分类/可见范围、描述、能力计数、管理应用按钮仍显示

#### Scenario: 已收录 key 渲染官方母图，未收录 key 回退字形

- **WHEN** 渲染上述 12 张卡
- **THEN** key 属于 `ICON_LIBRARY_KEYS` 的卡（chat / tokenapi / dive / skills）渲染 `<img>`（`https://center.fde2e.com/icons/{key}/64.png`，不含字形 svg）；未收录 key 的卡（bugsink / magpie / models / contact / tunnels / domains / webrtc / pay）渲染 lucide `<svg>` 且无 `<img>`

#### Scenario: 窄屏不溢出与退化可检出

- **WHEN** 视口 390×844 打开 `/apps`，或以删去 `AppIcon` 的变异源码运行断言
- **THEN** 390 下卡片图标/标题/徽章无横向溢出且 pageErrors 为空；删去 `AppIcon` 后「每张卡都有图标」与「已收录 key 渲染 img」两条断言失败
