# Proposal: fix-webmail-email-rendering

## Why

Webmail 读信页的邮件正文被 `td, th { padding: 4px 6px; border: 1px solid }` 强制加框，
任何基于 `<table>` 布局的邮件都会出现大量多余边框。同时服务端 sanitizer 剥掉了邮件
全部内联 `style`、`<style>` 与 `<svg>`，原始设计（背景、圆角、字号、logo、隐藏 preheader）
全部丢失。验证邮件唯一的外部图片是 1×1 隐藏跟踪像素，点「加载远程图片」后视觉上毫无
变化，用户误以为图片加载失败。

## What Changes

1. **读信 iframe 不再注入表格边框**：删除 `td, th` 的 padding/border 规则，保留
   `table { max-width: 100% }`、`img` 自适应等中性规则。
2. **保留安全内联样式**：sanitizer 允许 `style` 属性，按属性白名单 + 值黑名单（`url(`、
   `expression(`、`@import`、`var(`、反斜杠等一律拒绝）清洗后输出；`<style>` 块仍丢弃。
3. **保留安全内联 SVG**：允许只含展示元素的 SVG 子集（svg/g/path/circle/... + 几何/填充
   属性），拒绝脚本、事件属性、外链 href、`foreignObject`、动画与 `<use>`。
4. **丢弃隐藏跟踪像素**：`display:none` / `visibility:hidden` 或 1×1 的远程图片整节点
   丢弃，不计入 `blockedCount`、不弹「远程图片已拦截」横幅。

## Impact

- 规格：`webmail`（读信渲染与远程图片）。
- 代码：`server/internal/webmail/sanitize*.go`、`apps/web/src/components/webmail/message-body.tsx`。
- 安全边界：样式与 SVG 只在 sandbox iframe + CSP 内生效；不允许任何外链加载或脚本。
