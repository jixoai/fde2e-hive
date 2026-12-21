# webmail Specification

## ADDED Requirements

### Requirement: 邮件正文视觉保真与安全渲染

Webmail 读信 iframe MUST NOT 对邮件表格单元格注入边框或内边距等改变邮件设计的默认样式；
MUST 保留经过 sec 清洗的邮件内联 `style` 与安全内联 SVG 子集。清洗 MUST 拒绝脚本、
事件属性、外链 `href`/`url(...)` 与危险 CSS（`url(`、`expression(`、`@import`、`var(`、
反斜杠转义等）。`<style>` 块 MAY 继续丢弃。

隐藏跟踪像素（`display:none` / `visibility:hidden` 或 1×1 远程图片）MUST 被丢弃且 MUST NOT
计入「远程图片已拦截」数量或触发加载横幅。

#### Scenario: 表格布局邮件无多余边框

- **WHEN** 邮件用嵌套 `<table>` 布局，不含任何 `border` 属性
- **THEN** 读信正文不出现 iframe 注入的单元格边框；邮件自身内联边框/圆角/背景按原样呈现

#### Scenario: 内联 SVG 与隐藏 preheader

- **WHEN** 邮件的 logo 是内联 `<svg>`，且含 `display:none` 的 preheader 文本
- **THEN** SVG 正常渲染、preheader 保持隐藏；SVG 内的脚本与事件属性被移除

#### Scenario: 只有跟踪像素时不弹横幅

- **WHEN** 邮件唯一远程图片是 `display:none` 的 1×1 跟踪像素
- **THEN** 该节点被丢弃，`blockedCount=0`，不显示「远程图片已拦截」横幅
