# app-catalog Specification (delta: feat-hive-ui-app-icon-tabs-standard)

## MODIFIED Requirements

### Requirement: 应用图标展示与回退

accounts 用户端「我的应用」与首页快捷卡、hive 管理端「应用目录」/「应用中心」及侧栏应用组 MUST 通过标准件 `AppIcon`（`components/blocks/app-icon.tsx`）渲染应用图标；图标源 `{centerOrigin}/icons/{appKey}/{size}.png`（`VITE_CENTER_ORIGIN` 可覆盖，默认 `https://center.fde2e.com`；`inline` 形态取 32 档）；加载失败或未收录 MUST 回退 lucide 单色字形（不出现破图、不阻塞卡片）。图标装饰（`aria-hidden`），应用名以文本呈现。**任何路径都 MUST NOT 出现 CSS 圆角裁剪**：有母图时外层与 `img` 均无 `rounded-*`/`overflow-hidden`，`img` 用 `object-contain` + `size-full`，形状交给预成型超椭圆资产；字形兜底也不画圆角底片（无 `rounded-*`、无 `--glass-control`、无背景色、无内距），裸 lucide 字形（桌面 tile `size-1/2`，`inline` 形态 `size-full`）。`inline` 形态为侧栏/菜单 16px 专用：容器 `size-4`（可被 className 覆盖）、无底、无内距。裸 `<img>` 引用 `/icons/` 或 `appIconUrl` 只允许出现在 `components/blocks/app-icon.tsx`（应用中心等显式来源统一经 `AppIcon src` 走同一无裁剪路径）；lint `agent-ui/no-app-icon-crop` 门禁。

#### Scenario: 有母图应用渲染图标库图

- **WHEN** 外部客户打开 accounts「我的应用」，服务端返回 `chat`、`dive`、`tokenapi`
- **THEN** 对应卡片图标 tile 内为 `<img src="https://center.fde2e.com/icons/chat/64.png">`（dive/tokenapi 同构），
  图片 `aria-hidden`，卡片名称为可读文本

#### Scenario: 加载失败或无母图时回退字形

- **WHEN** `<img>` 触发 `error` 事件，或应用 key 不在图标库（如 `bugsink`、`magpie`、未知 key）
- **THEN** 同一容器内改渲染对应 lucide 字形（无图 key 用映射字形；未映射 key 用默认字形），
  容器 class 不含 `rounded-*`/`glass-control`/`overflow-hidden`、计算 `border-radius` 为 `0px`、无背景色，不显示破图

#### Scenario: 图标库环境变量可覆盖

- **WHEN** 构建时设置 `VITE_CENTER_ORIGIN=https://alpha-center.fde2e.com`
- **THEN** `appIconUrl` 返回 `https://alpha-center.fde2e.com/icons/{key}/{size}.png`（去除重复尾斜杠）

#### Scenario: 有母图路径不二次圆角裁剪

- **WHEN** 渲染有母图的 `AppIcon`（如 `appKey="chat"`）并检查 DOM
- **THEN** 从 `img` 到直接图标壳层 `[data-slot="app-icon"]` 之间无 `overflow-hidden` 容器（`Card` 等页面布局容器不计）；`[data-slot="app-icon"]` 的 class 不含 `rounded-*` 与 `overflow-hidden`，内部 `img` 的 class 不含 `rounded-*` 且 `border-radius` 计算值为 `0px`

#### Scenario: 全出血方形上传母图按原图呈现

- **WHEN** 图标库某 key 的上传母图为全出血方形（四角 alpha=255，如 `tokenapi` 的 `center.fde2e.com/icons/tokenapi/*.png`）
- **THEN** `AppIcon` 仍按原图完整渲染（`object-contain`、不叠 `rounded-*`/`overflow-hidden`），不为其新增圆角或超椭圆遮罩；上传契约「正方形 8-bit PNG、512..1536」不变——是否自带超椭圆轮廓由上传者决定，UI 不再二次造型

#### Scenario: inline 形态（侧栏/菜单 16px）

- **WHEN** 渲染 `<AppIcon appKey="chat" inline className="size-4" />` 或 `<AppIcon appKey="bugsink" inline className="size-5" />`
- **THEN** 容器 class 含 `size-4`（无 `size-10`/无内距/无底/无 `rounded-*`），有母图时 `img` 的 `src` 为 `{centerOrigin}/icons/{key}/32.png`；无母图时字形 `svg` class 含 `size-full`；className 覆盖生效（`size-5` 不再含 `size-4`）

#### Scenario: 显式 src 走同一无裁剪路径

- **WHEN** 应用中心为应用渲染本地预览或中心母图来源的图标（`<AppIcon appKey={key} src={source} />`）
- **THEN** 容器 `data-image="true"`、无 `rounded-*`/`overflow-hidden`，`img` 为 `object-contain`；`src` 失败触发 `error` 后回退裸字形（`data-image="false"`，无 `img`）
