# Hive 视觉契约（solid-glass + shadcn/ui）

> 本文件是 Hive 所有页面/重设计的**硬约束**。源：`apps/web/src/glass.css`、`apps/web/vendor/solid-glass.css`、
> `apps/web/src/components/ui/**`。完整证据（15 张实拍、TOKENS.json）在本地
> `.agents/reports/hive/visual-contract/`（不入库）；契约文本随仓库演进。
>
> 任何设计与实现（含 OpenDesign 产物）必须逐条满足 §8 验收清单；
> 主按钮/材质/色彩/密度/五态的违例视为不合格，不进入评审。

## 2. 组件白名单

### 2.1 页面允许使用的 shadcn 官方件（36 个，`src/components/ui/**`）

| 用途 | 官方件 |
|---|---|
| 动作 | `Button`、`Spinner`、`Kbd` |
| 数据展示 | `Table`、`Card`、`Badge`、`Avatar`、`Progress`、`Skeleton` |
| 表单 | `Input`、`Textarea`、`Select`、`Checkbox`、`RadioGroup`、`Switch`、`Label`、`Field`、`InputGroup` |
| 导航 | `Sidebar`、`Breadcrumb`、`Pagination`、`Tabs`、`Command` |
| 浮层 | `Dialog`、`AlertDialog`、`Sheet`、`DropdownMenu`、`Popover`、`Tooltip` |
| 反馈与状态 | `Alert`、`Empty`、`Sonner`（toast） |
| 布局与结构 | `Separator`、`ScrollArea`、`Collapsible`、`Item` |

### 2.2 业务组合块（26 个，`apps/web/src/components/blocks/**`，官方件之上唯一允许的复用层）

`PageHeader` · `ListPageLayout` · `Toolbar` · `DataPagination` · `EmptyState` · `ErrorState` · `ErrorBlock` · `TableSkeletonRows` / `TableStateRow` · `MobileCardList` / `MobileCardSkeleton` · `StatusBadge` · `RowActions` · `ConfirmDestructive` · `OneTimeSecretDialog` · `CopyButton` / `CopyableId` · `PermissionPicker` · `PageHeader` · `AppSidebar` · `AccountMenu`（NavUser）· `NotificationMenu` · `CommandPalette` · `ScopeSwitcher` · `ShortcutHelp` · `BrandMark` · `RecentActivity` · `LoginForm` / `RegisterForm` / `ChangePasswordForm`

### 2.3 禁用行为（出现即不合格）

1. **手写仿制官方件**：页面里手搓 JSX 顶替 Button/Badge/Table/Empty/Dialog 一律违例；缺件走 openspec 收编，不在视图层造。
2. **第三方组件库/图标语言**：禁 MUI/AntD/material-icon-theme/彩色图标集/emoji 当图标；图标只用 lucide 单色。
3. **硬编码色**：禁 hex、`rgb()`、Tailwind 原始色板（`bg-blue-500`、`text-emerald-600`）；只用语义令牌。现状基线：`src`（除 `ui/`）硬编码 hex = 0 处。
4. **`dark:` 颜色覆写**：语义令牌自带两套值；唯一允许的 `dark:` 是主题切换图标的显隐（`theme-toggle.tsx`）。
5. **覆写官方几何**：不改 Button 高度/内距/字号、Table 单元格 padding、Card 圆角——官方件的 geometry 是密度契约的一部分。
6. **自造材质**：禁自加 `backdrop-blur-*`、外发光、渐变高光、彩色阴影、liquid-glass 类效果；材质只出自 vendor 的 rim / hairline / shadow。
7. **第二套选中态**：悬停/选中/展开统一 `--glass-state`（`glass-chosen` / `data-active` / `aria-expanded`），禁自造「激活色」。
8. **页面级 z-index**：禁 `z-[数字]`；浮层用官方件的内建层叠，业务浮层认领 `--layer-*`。
9. **`space-y-*` 布局**：一律 `flex flex-col gap-*`（官方 ui 文件内的既有例外除外）。
10. **自写骨架/空态/Toast**：用 `Skeleton` / `Empty` / `sonner`，禁 `animate-pulse` div 与自制空态块。

---

## 3. 版式与密度

### 3.1 页面骨架（唯一合法骨架）

```
┌ 侧栏 288 ┬─────────────────────────────────────────────────────┐
│ glass    │ 顶栏 56（sticky · glass-panel）：抽屉/作用域/⌘K/通知/主题/账户 │
│ -panel   ├─────────────────────────────────────────────────────┤
│          │ 面包屑（组 › 页面）                                  │
│          │ PageHeader：eyebrow(12) + h1(24/600) + 一句目的(14) + 主操作(1 个) │
│          │ [MetricBand 1–4 张指标卡]（可选）                     │
│          │ Toolbar：搜索 / 筛选 / 刷新                          │
│          │ Content：Table｜Card 列表｜表单｜活动流               │
│          │ Footer：分页 / 计数（0 行不渲染）                     │
└──────────┴─────────────────────────────────────────────────────┘
```

- 主操作**只有 1 个**（默认墨面 `Button`），次操作 `variant="outline"` 或收进 `⋯`。
- `PageHeader` 的 `<sm` 下动作区满宽（thumb-reach），h1 不折行。
- 内容区统一 `data-glass="flat"`（列表/网格不加 blur）。

### 3.2 列表与表格

- 桌面：官方 `Table` 外包 `rounded-lg border`（vendor 自动给最薄板面），`TableHeader` 用 `bg-muted`，行高 53px（单行）、表头 40px、单元格 padding 8px。
- 行操作收敛为单一 `⋯`（`RowActions` → `DropdownMenu`）；破坏性动作在菜单里用 `text-danger` + 二次确认（`ConfirmDestructive`，不可逆需键入名称）。
- 粘性操作列必须用不透明等价色：表头 `bg-surface-header`，单元格 `bg-surface-card`，悬停 `group-hover:bg-row-hover`。禁止用半透明 `bg-card` / `bg-muted`。
- 列宽优先级：**主标识 → 状态 → 操作** 必须在 1024 首屏可见；所有者/服务/时间等次列在 `<lg` 隐藏（现状用 `max-md:hidden`，1024 下会挤进横向滚动，见 §6 反例 1）。
- 0 行：`ListPageLayout` 不渲染 footer；空态用整行 `TableStateRow`（桌面）或 `EmptyState`（无表场景）。
- 移动（<768）：表格 DOM 不渲染，改 `MobileCardList`（`ItemGroup` + `Item variant="outline"`）；加载骨架 `MobileCardSkeleton` 与卡片同高。

### 3.3 卡片、表单与设置页

- 卡面 = `Card`（`--card`，圆角 19.6px = `rounded-xl`，padding 16px（`size="sm"` 时 12px），无 border；官方件的 `ring` 被 vendor 的玻璃描边接管，不要再补描边）。
- 卡内结构只用 `CardHeader`（标题+说明+`CardAction`）/ `CardContent` / `CardFooter`，禁止全塞进 Content。
- 指标卡：数字 24/600 + `tabular-nums`，下面一行 12px 口径；**每个数字必须有单位/口径/上限/下一步**，禁止孤立数字。
- 表单用 `FieldGroup`/`FieldSet` + `Field`（禁 raw div + label）；错误用 `data-invalid` + `aria-invalid`；说明用 `FieldDescription`。
- 设置页：`xl` 起两栏 `minmax(0,1fr) + 22rem`（左表单 / 右变更摘要），`xl` 以下单列；变更摘要卡 `xl:sticky xl:top-4`。
- 吸底保存栏：`sticky bottom-4` + `rounded-xl border bg-card/95`；**内容区必须预留等于栏高的底部留白**（现状缺，见 §6 反例 2）。
- 选项型表单（2–7 项）用 `RadioGroup`/`ToggleGroup`，禁循环 `Button` 手管激活态。

### 3.4 断点行为

| 断点 | 行为 |
|---|---|
| ≥1280（xl） | 设置页两栏；指标带 4 列；能力选择器三栏（主体 / 目录 / 摘要） |
| ≥1024（lg） | 表格全列或仅隐藏最弱次列；页内不出现横向滚动（横滚只允许在 `table-container` 内） |
| 768–1023（md） | 侧栏仍展开（288px）；能力选择器降为单列堆叠；表格保留但次列隐藏 |
| <768 | 侧栏转 Sheet；列表转卡片；主操作满宽；对话框可全屏 Sheet |
| 390 | 单列卡片；触控热区 ≥44px；禁横向滚动 |

---

## 4. 材质规则

| 层级 | 什么时候用 | 令牌/类 | 视觉 |
|---|---|---|---|
| 面板（最薄） | 侧栏、顶栏、裸框容器、`Item variant="outline"` | `.glass-panel` / `--panel` | 4.5%（暗）/ 44%（亮）板面 + 顶线 + 发丝 |
| 卡片（中） | 内容卡、列表容器 | `.bg-card` / `--card` | 46%（暗）/ 60%（亮），blur 26px |
| 浮层（最厚） | 菜单、对话框、Toast、Tooltip、Select 弹层 | `.bg-popover`（自动） | 96% + 双投影，浮起感最强 |
| 控件（清玻璃） | 次级按钮、Kbd、chip、消息气泡 | `.glass-control` | 7%（暗）/ 55%（亮），blur 14px |
| 输入框 | Input/Textarea/Select 触发器 | `--field` + `--field-rim` + `--field-edge` | 顶部受光 + 发丝，聚焦只改线色 |

**规则**
1. **暗色是原态**：任何设计先给暗色稿；亮色是「日光」变体，不是反相。
2. **不用 flat 白卡**：内容卡即使不想模糊，也用 `data-glass="flat"`（只关 blur，保留面/边/影），不是 `bg-white`。
3. **厚度严格递增**：panel < card < popover；禁止把侧栏做成卡片、把菜单做成面板。
4. **不叠边框**：玻璃面自带 `inset` 描边；再写 `border` 会出现第二圈轮廓。唯一例外是 `border-dashed` 的语义框（错误块）。
5. **透明窗口（悬浮球/WorkUI/ManageUI）禁 HTML 阴影**：`box-shadow`/`drop-shadow` 溢出窗口 bounds 会被真实窗口裁掉；光影只能由元素内部像素承担。
6. **性能**：长列表/网格一律 `data-glass="flat"`；`glass.css` 是全仓唯一可声明 `backdrop-filter` 的地方（且只用于关闭）。
7. **亮色层次靠影不靠边**：日光下卡片与页面差 2–3 级明度，靠 `--glass-shade` 分层；加边框会显脏。

---

## 5. 五态（每页必须显式实现，不是兜底）

| 状态 | 形态 | 组件（唯一合法来源） | 要求 |
|---|---|---|---|
| 加载 | 与内容同形的骨架 | `TableSkeletonRows`（5 行、h-5、逐列宽度）/ `MobileCardSkeleton` / `Skeleton`（卡片 h-24、表单 h-72） | 骨架高度≈内容高度，不跳动；禁转圈占整页 |
| 空 | 图标 + 人话标题 + 一句价值 + **1 个主操作**（+ 次操作） | `EmptyState`（官方 `Empty` 组合）；表格场景 `TableStateRow` | 禁「暂无数据 / Nothing here yet」；禁空态无 CTA；0 行不渲染分页 |
| 错误 | 人话标题 + 原因 + 建议动作 + 主操作；原始错误码只进「技术详情」折叠 | 行内/局部 `ErrorState`（`Alert destructive`）；整块 `ErrorBlock`（`Empty` 大块 + dashed 框） | 错误分型走 `lib/errors.ts::errorInfo()`：401→登录过期、403→能力不足、404→对象不存在、409→冲突、429→限流倒计时、5xx→暂不可用、网络→离线；禁裸错误码上首屏 |
| 无权限 | 就地「权限不足」态（说明 + 申请路径），不跳走、不白屏 | `CapabilityGate`（能力探测 `can(x)`）与 `RequireAdmin variant="inline"` | 禁身份枚举 `accountType=="admin"`；能力集由服务端下发 |
| 成功 | 行内更新 + `toast.success`；一次性凭据走专用对话框 | `sonner` + `OneTimeSecretDialog` | 明文字段只显示一次；复制成功/失败都要有回执 |

**读数纪律**：`无数据 = 0` 与 `取数失败` 必须视觉可分（`MetricErrorCard` vs `MetricCard`）；取数失败给就地重试，禁止用破折号含混。

---

## 6. Do / Don't（各 8 条，均附实拍）

### Do

| # | 做法 | 证据 |
|---|---|---|
| D1 | **暗色先判**：层级、对比度、玻璃厚度都在暗色下自证，再给亮色 | 本地视觉契约报告 |
| D2 | **页头三件套**：h1 说身份、description 说目的、右上恰好 1 个主操作 | 本地视觉契约报告 |
| D3 | **状态用三件套**：`soft` 底 + `soft-foreground` 字 + `line` 描边，文案与人话一致（生效中/已过期） | 本地视觉契约报告 |
| D4 | **壳层玻璃、内容 flat**：侧栏/顶栏 `glass-panel`，内容区 `data-glass="flat"` | 本地视觉契约报告 |
| D5 | **指标有口径**：数字 + 上限 + 「最多 5 条同时生效」一句话 | 本地视觉契约报告 |
| D6 | **行操作收敛**：每行只有 `⋯`，破坏性动作进菜单并二次确认 | 本地视觉契约报告 |
| D7 | **渐进披露**：主体卡 + 能力目录 + 变更摘要三栏，选择即见影响 | 本地视觉契约报告 |
| D8 | **危险选项就地解释**：三种注册模式各自列出「影响」，保存前有变更摘要 | 本地视觉契约报告 |

### Don't

| # | 反例（实拍） | 为什么错 | 正确做法 |
|---|---|---|---|
| X1 | 1024 下域名/令牌表的 `状态`·`时间` 被粘性操作列压住，`最近使` 表头只剩半字（本地视觉契约报告、本地视觉契约报告） | 首屏读不到状态＝列表失效；半字截断违反「静止态不得出现半个字形」 | 主标识→状态→操作优先；次列 `<lg` 隐藏或进详情 Sheet |
| X2 | 设置页吸底保存栏盖住最后一张卡的 39px（bar top 820 / card bottom 859，本地视觉契约报告）；1024 下直接压住第二张卡的标题（证据见本地视觉契约报告） | 内容被栏体遮挡且无提示 | 内容区预留 `pb` = 栏高（64）+ 16px |
| X3 | 令牌列表作用域徽章在 1024 换行，行高由单行 53px 撑到 57/61px（1440 全部为 53px；本地视觉契约报告） | 行高抖动破坏扫读节奏；「领取 TURN 凭证」这类长标签把整行拉高 | 最多 2 个徽章 + `+N` 折叠，或整组进详情 |
| X4 | 能力页 1440 三栏中右栏仅 292px，「已选 3 / 22」「风险 0 项」被拆行（证据见本地视觉契约报告） | 22rem 硬宽 + 长文案导致摘要可读性崩塌 | 右栏 ≥320px 或 1280 以下改两栏；数字与单位不拆行 |
| X5 | 把品牌 teal 当主按钮/大面积底 | teal 是锚点，不是动作色；大面积高饱和会盖过内容 | 主按钮＝墨面 `--primary`；teal 只做图标/弱底/焦点强调 |
| X6 | 给「成功」上 emerald-500、给「警告」上 amber-500 | 第二套语义色＝第二套语言，暗色下对比度失控 | 只用 `--color-success/warning/danger/info` 四族 |
| X7 | 列表卡再叠 `backdrop-blur` 或写死 `bg-white/80` | 长列表按卡计价模糊，滚动掉帧；亮色下与页面底冲突 | `data-glass="flat"` + `--card` |
| X8 | 12px 排表格正文/整段说明；或卡片里再套一层带 border 的「卡中卡」 | 阅读字号低于 14px；双层描边显脏 | 正文 ≥14px；卡内分区用 `Separator` / `bg-muted/40`，不再加框 |

---

## 7. 最容易被 OpenDesign 破坏的 5 条（写进任何 brief 的第一屏）

1. **主按钮/强调色被染成品牌 teal 大色块**。正确：动作＝墨面 `--primary`；teal＝锚点、图标、弱底、选中强调。
2. **自造材质**：渐变面、外发光、彩色阴影、liquid-glass 高光、玻璃上加 border。正确：材质只有 vendor 的 rim（顶光）+ hairline（发丝）+ shade（下方投影），面永远中性。
3. **卡片套卡片 + 任意圆角**：卡内再包一层带边框的圆角块、或写 `rounded-[13px]`。正确：卡内用 `Separator`/`bg-muted/40` 分区；圆角只取 sm/md/lg/xl/2xl 档。
4. **色彩与图标越界**：hex、Tailwind 原始色板、第二套语义色、彩色图标/emoji/插画图标。正确：语义令牌 + lucide 单色。
5. **破坏密度与五态**：12px 正文、无口径数字、空态无主操作、错误码上首屏、移动端不卡片化、1024 出现页面级横滚。正确：按 §3 密度与 §5 五态交付。

---

## 8. 验收清单（可机械判定，交付前逐条自证）

| 判据 | 判法 | 通过线 |
|---|---|---|
| 令牌完整性 | 产物 CSS 中每个被引用的 `--color-*` / `--glass-*` 都有定义；关键交互态在渲染层 computed style 命中 | 0 缺失 |
| 文字对比度 | 渲染层实测（含半透明合成）：正文 ≥4.5:1；图标/边框 ≥3:1 | 0 例外 |
| 透明度禁令 | 承担文字的色值不得带 `/80` 之类修饰符 | 0 处 |
| 字号阶梯 | 同容器内读数/辅助 ≤ 标题字号；正文 ≥14px | 0 倒挂 |
| 间距栅格 | 只取 4/8/12/16/20/24/32/40/48/64 | 0 越档 |
| 触控目标 | 移动端可交互热区 ≥44px | 0 例外 |
| 焦点可见 | 焦点环由单一全局规则定义（`--focus-line`） | 选择器只出现一处 |
| 单行文案 | 按钮/徽章/页签行盒数 = 1（`Range.getClientRects()` 去重 top） | 0 折行 |
| 无截断 | 静止态无半个字形；表格横滚只在 `table-container` 内 | 0 例外 |
| 页面无横滚 | `documentElement.scrollWidth === clientWidth`（390/1024/1440） | 0 溢出 |
| 行高稳定 | 同表各行高度差 ≤1px（徽章/标签不得撑行） | 0 抖动 |
| 五态齐全 | 每页 5 态各有专属证据帧 | 5/5 |
| 材质守恒 | 无自造 blur/shadow/gradient；`backdrop-filter` 声明只在 `glass.css` | 0 违例 |

**快速自检命令**（在 `apps/web` 下）：

```bash
# 硬编码色 / 魔数层叠 / space-y（应全为 0，ui/ 官方件例外除外）
grep -rnE '#[0-9a-fA-F]{3,8}\b' src --include='*.tsx' --include='*.ts' | grep -v 'ui/' | wc -l
grep -rnE 'z-\[[0-9]+\]' src --include='*.tsx' | wc -l
grep -rn 'space-y-\|space-x-' src --include='*.tsx' | wc -l
# 自造模糊（应只有 glass.css 一处）
grep -rn 'backdrop-blur' src --include='*.tsx' | wc -l
```

---

## 9. 截图与复现说明

- 15 张截图由**构建产物**（`apps/web/dist`）+ **只读 mock API**（固定 fixtures）渲染，未触碰生产。
- 视口：1440×900（暗/亮）、1024×768（暗），DPR=2；`prefers-reduced-motion: reduce`，字体加载完成后 450ms 稳定期截图。
- 每张图的 route / theme / viewport / 字节数 / sha256 见 `manifest.json`。
- 页面与主题对应关系：`/`（总览）、`/domains`（域名列表）、`/tokens`（令牌页）、`/capabilities?accountId=…`（能力选择器）、`/settings`（设置页）。
