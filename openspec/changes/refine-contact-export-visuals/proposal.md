# Proposal: refine-contact-export-visuals

## Why

Owner 2026-12-21 复核联系线索导出后指出：HTML / PDF / PNG 的视觉仍不像 solid-glass，
存在大量不必要的内框、描边和空字段占位；HTML 使用 grid 行对齐，短卡片会留下整行空白，
没有真正利用瀑布布局。同时 XLSX「页面来源」列直接输出了
`page=contact-personal;mode=personal;t=...` 这类内部追踪串，不可读。

## What Changes

1. **HTML 改为真正的瀑布流**：用 CSS multi-column（3 / 2 / 1 列）替代
   `grid-template-columns`；卡片 `break-inside: avoid`，短卡不再撑出整行空白。
2. **视觉回到 solid-glass 的「边缘材质」**：直接使用
   `apps/web/vendor/solid-glass.css` 的 daylight 令牌与玻璃 shadow 组合；去掉
   stat / badge / chip / message / card-foot 上不必要的 `border` 与分隔线，只保留
   rim + hairline + shade 的面材质。HTML 内联完整 light 令牌，不再散落近似 hex。
3. **删掉无信息量的占位与重复**：个人线索无画像、企业无线索部门/痛点时不再输出
   「未填写…」区块；meta 行不再重复来源（来源只在卡片脚出现）。PDF / PNG 同步。
4. **PDF / PNG 同源收敛**：统一卡片边缘材质与留白，去掉卡片脚分隔线；修正 PNG 页头
   内容相对面板向左偏移的问题。PDF 继续保持 A4 矢量、卡片不拆页与页码。
5. **XLSX 页面来源可读化**：`page=contact-personal` → 「联系页 · 个人版」，
   `page=contact-v3;qs=12` → 「联系页 v3 · 12 问」；订阅邮件纯文本同样使用该标签。
   CSV 的 18 列原始 `openB` 契约保持不变。

## Non-goals

- 不改导出 API、筛选、行数上限、文件命名或 CSV 契约。
- 不引入 Node / 浏览器渲染依赖；HTML 仍是单文件、无外部资源。
- 不重做邮件 HTML 的 email-safe table 布局（邮件客户端约束不同）。
- 不改线索入库数据，只改展示层。

## Impact

- Affected specs: `contact-hub`（美化导出 solid-glass 要求）
- Affected code: `server/internal/contact/export/{html.go,layout.go,pdf.go,png.go,model.go,xlsx.go}`、
  `server/internal/contact/mailer.go`、相关测试
