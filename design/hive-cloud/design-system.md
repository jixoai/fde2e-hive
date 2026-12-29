---
name: hive-cloud
sources:
  - apps/web/vendor/solid-glass.css
  - apps/web/src/glass.css
---

# hive-cloud

Hive 控制台（solid-glass 暗色＝设计原态）的设计系统文件。本目录是**设计物**，值镜像生产令牌 `apps/web/vendor/solid-glass.css` 与 `apps/web/src/glass.css`；实现必须引用生产 token，禁止复制本目录 CSS 到 `apps/web`。`design-lint.mjs` 读取四张表；`oklch` 已换算为浏览器实际渲染的 sRGB 近似值（Chrome canvas 实采）。

## Colors

| Token | Value | Use |
| --- | --- | --- |
| `--bg` | `#0d0d0d` | 页面底（`--background`） |
| `--fg` | `#fafafa` | 主文字（`--foreground`） |
| `--fg-2` | `rgba(250,250,250,0.82)` | 次级文字/表格主值 |
| `--muted` | `#a4a4a4` | 弱化文字（`--muted-foreground`） |
| `--muted-2` | `rgba(250,250,250,0.68)` | 三级弱化文字 |
| `--card` | `rgba(48,48,48,0.46)` | 玻璃卡面（`--card`，叠在 `--bg` 上约 `#1d1d1d`） |
| `--surface-card` | `#1d1d1d` | 卡面不透明等价色（`--color-surface-card`） |
| `--surface-header` | `#272727` | 表头/粘性列不透明等价色（`--color-surface-header`） |
| `--popover` | `#1b1b1b` | 浮层/对话框/菜单/Toast（`--popover`） |
| `--row-hover` | `#202020` | 行悬停（`--color-row-hover`） |
| `--primary` | `#ebebeb` | 主按钮/品牌标识底（暗色 `--primary`） |
| `--primary-fg` | `#121212` | 主按钮文字（`--primary-foreground`） |
| `--brand` | `#54d2a4` | 品牌 teal 400，唯一强调色：导航选中、焦点环、强调徽章（`--brand`） |
| `--brand-fg` | `#071a13` | 品牌色底上的文字 |
| `--brand-soft` | `rgba(84,210,164,0.14)` | 品牌强调软底（选中项/强调徽章） |
| `--success` | `#82e499` | 成功-文字/图标（`--color-success`） |
| `--success-soft` | `#17321e` | 成功软底 |
| `--success-line` | `#418954` | 成功描边（对卡面 ≥3:1） |
| `--danger` | `#ff918e` | 危险-文字/图标（`--color-danger`） |
| `--danger-soft` | `#472020` | 危险软底 |
| `--danger-line` | `#c25656` | 危险描边/错误 Alert 边 |
| `--destructive` | `#ff6467` | destructive 按钮文字（`--destructive`） |
| `--warning` | `#ffc667` | 警示-文字/图标（`--color-warning`） |
| `--warning-soft` | `#3e2909` | 警示软底 |
| `--warning-line` | `#9d712d` | 警示描边 |
| `--info` | `#92c9ff` | 信息-文字/图标（`--color-info`） |
| `--info-soft` | `#1a2f49` | 信息软底 |
| `--info-line` | `#507cb5` | 信息描边 |
| `--neutral-soft` | `rgba(255,255,255,0.07)` | 中性徽章/图标软底（`--color-neutral-soft`） |
| `--neutral-line` | `#7a7a7a` | 中性徽章描边（`--color-neutral-line`） |
| `--sidebar` | `rgba(4,4,4,0.55)` | 侧栏最薄玻璃板（`--sidebar`） |
| `--border` | `rgba(255,255,255,0.11)` | 分隔线/描边（`--border`） |
| `--input` | `rgba(255,255,255,0.13)` | 输入框/描边按钮边（`--input`） |
| `--glass-rim` | `rgba(255,255,255,0.16)` | 玻璃面顶部高光（`--glass-rim`） |
| `--glass-edge` | `rgba(255,255,255,0.06)` | 玻璃面外发丝边（`--glass-edge`） |
| `--white` | `#ffffff` | 主按钮顶部 rim 高光（不用于文字/底色） |
| `--black` | `#000000` | 阴影/backdrop 基色（仅 alpha 合成用） |

## Fonts

| Token | Value | Use |
| --- | --- | --- |
| `--font-sans` | `"Geist Variable", ui-sans-serif, system-ui, -apple-system, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei UI", "Microsoft YaHei", sans-serif` | 界面正文/标题（拉丁 Geist，CJK PingFang/雅黑 UI） |
| `--font-mono` | `"Geist Mono Variable", ui-monospace, "Cascadia Code", "Cascadia Mono", Consolas, "SFMono-Regular", Menlo, "Microsoft YaHei UI", monospace` | AccessKeyId 掩码、域名、RR/值/Endpoint、ID、时间 |

字号级：h1 24/1.3 · 面板标题 16/1.5 · 正文 14/1.5 · 表格与表单 13/1.5 · 辅助/徽章 12/1.5。字重三档：400 正文、500 标签/控件、600 标题/强调。

## Spacing

| Token | Value | Use |
| --- | --- | --- |
| `--space-0.5` | `2px` | 徽章/标签内微距、头像描边内缩（Tailwind `0.5`） |
| `--space-1` | `4px` | 图标与文字微距、按钮内（Tailwind `1`） |
| `--space-1.5` | `6px` | 徽章内距、按钮 gap、图标与文字（Tailwind `1.5`） |
| `--space-2` | `8px` | 行内控件间距、按钮 gap（Tailwind `2`） |
| `--space-2.5` | `10px` | 单元内边距、表格单元格（Tailwind `2.5`） |
| `--space-3` | `12px` | 卡片内块间距、网格 gap（Tailwind `3`） |
| `--space-3.5` | `14px` | 卡片/对话框内边距（Tailwind `3.5`） |
| `--space-4` | `16px` | 面板内边距、区块间距（Tailwind `4`） |
| `--space-5` | `20px` | 页面内容顶距/对话框内边距（Tailwind `5`） |
| `--space-6` | `24px` | 页面左右边距、区块间距（Tailwind `6`） |
| `--space-8` | `36px` | 移动触控最小高度、大空态留白（Tailwind `8-9`） |

> 控件高度（28/30/32/36/40/48px）是尺寸而非间距，不在 spacing token 内。

## Radii

| Token | Value | Use |
| --- | --- | --- |
| `--r-sm` | `0.525rem` | 小控件/导航项/图标底（`--radius-sm`） |
| `--r-md` | `0.7rem` | 按钮/输入框/下拉/行选中（`--radius-control`） |
| `--r-lg` | `0.875rem` | 统计卡/内嵌卡/Tab 托盘（`--radius-lg` / `--radius`） |
| `--r-xl` | `1.225rem` | 玻璃面板/对话框/侧栏板（`--radius-xl`） |
| `--r-pill` | `999px` | 状态徽章/账户胶囊/头像 |

## Usage

- 强调色唯一：`--brand`（teal 400）。每屏至多两处显著使用（导航选中 + 一个主操作/焦点/强调徽章）；链接用 `--fg-2` 下划线，不与主按钮争 teal。主按钮是 `--primary` 实底（灰墨色玻璃），不是 teal；状态色只表状态（success 色相 150 与品牌 166 分离）。
- 材质来自 solid-glass：面板＝`--card` + 顶部 rim + 外发丝边 + 落影（`--shadow-card`）；浮层/对话框＝`--popover` + 更强落影（`--shadow-pop`）；列表/表格区域不做额外 blur（对应生产 `data-glass="flat"` 性能收窄）。
- 图标只用 lucide 单色（`currentColor`，1.75px 描边）；不出现 emoji、彩色第三方图标、手绘插画。
- 深色是设计原态；不提供独立亮色方向。不在文字说明里描述样式/材质（删除测试）。
