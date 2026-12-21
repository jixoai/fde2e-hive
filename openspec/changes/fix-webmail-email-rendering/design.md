# Design: fix-webmail-email-rendering

## 1. 根因

- `message-body.tsx` 的 `buildSandboxDocument` 注入了
  `td, th { padding: 4px 6px; border: 1px solid ${colors.border}; }`。营销/事务邮件
  普遍用嵌套 `<table>` 排版，每个单元格都被加上边框。
- `sanitize.go` 丢弃 `style` 属性、`<style>` 与 `<svg>`，导致邮件视觉设计丢失，深色主题下
  正文退化为无层级的暗色块。
- 验证邮件的唯一远程图片是 Resend 1×1 隐藏像素；渲染后 `display:none` 不可见，而内联
  SVG logo 被剥离，所以「加载远程图片」没有任何可见反馈。

## 2. 内联样式白名单

`sanitizeInlineStyle` 只接受白名单 CSS 属性（颜色、背景色、边框、圆角、间距、尺寸、
字体、排版、表格布局、`display`/`position`/`overflow`/`opacity`/`box-shadow` 等），
逐条验证：

- 属性名必须在白名单中；拒绝 `--*` 自定义属性。
- 值拒绝反斜杠、`url(`、`expression(`、`javascript:`、`@import`、`var(`、`attr(`、
  `behavior`、`-moz-binding`、`<`、`>`、控制字符。
- `display`、`position`、`visibility` 仅接受固定枚举值（如 `position` 仅 `static|relative`）。
- 长度上限 4000 字符；`!important` 保留（邮箱内联样式常见）。

样式只在 sandbox iframe + CSP 内生效：CSP 禁止外链样式与脚本，不需要额外源站限制。

## 3. 内联 SVG 白名单

- 仅当 `html.Node.Namespace == "svg"` 时走 SVG 分支；允许标签：`svg, g, path, circle,
  ellipse, rect, line, polyline, polygon, defs, lineargradient, radialgradient, stop,
  clippath, mask, symbol, title, desc, text, tspan`。
- 丢弃子树：`foreignobject, script, style, image, use, a, animate*, set, filter,
  pattern, switch, marker`。
- 属性白名单：几何/变换/填充/描边/渐变/可访问性；`style` 复用内联样式清洗；`href` /
  `xlink:href` 不放行；任何值中的 `url(` 仅允许本地片段 `url(#safe-id)`。
- SVG 与 HTML 同样受 iframe sandbox + CSP 约束，不能加载外部资源。

## 4. 跟踪像素

`img` 渲染前先扫描属性：`style` 含 `display:none` / `visibility:hidden`，或 `width` /
`height` 均 ≤1 的远程 http(s) 图片，直接跳过整个节点，不写 `data-blocked-src`，不增加
`blockedImages`。`cid:` 与可见远程图片行为不变。

## 5. iframe 默认样式

删除 `td, th` 边框规则；保留 `table { max-width: 100% }`、`img { max-width: 100%; height:
auto }`、`blockquote/pre` 基础排版。`<style>` 块仍丢弃（只影响媒体查询等增强样式，正文
仍以内联样式为准）。
