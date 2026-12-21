# Proposal: contact-export-formats

## Why

Owner 2026-12-21 要求：联系线索导出目前只有 CSV；需要支持 XLSX，以及经过美化的
HTML / PDF / PNG 导出（对齐产品统一 solid-glass 设计语言，桌面与移动端同时友好，
PNG 按 Pad 标准出图）；订阅邮件模板（新表单通知 + contact@ 外部来信转发）也需要同步
升级为同一套 solid-glass 设计语言，而不是纯文本。

## What Changes

1. **多格式导出 API**：`GET /api/admin/contact/export?format=csv|xlsx|html|pdf|png`
   （缺省 `csv`，18 列 CSV 契约不变、零破坏）。沿用现有 `status/type/q/ids` 过滤与
   `contact:read` 能力门、`no-store`。文件名带日期与格式后缀；响应头按格式设置
   `Content-Type` / `Content-Disposition`。
2. **共享展示模型与 solid-glass 令牌**：从 `Submission`（含历史 jsonb 键）派生统一的
   线索视图模型；色板直接取自 `apps/web/vendor/solid-glass.css` 的 daylight / dark
   令牌（表面、边缘 rim/hairline/shade、品牌 teal、四族状态色），不另造视觉语言。
3. **XLSX**：excelize 生成双 sheet 工作簿——`线索`（18 列 CSV 同构数据 + 表头样式、
   冻结窗格、筛选、列宽、自动换行、状态色）+ `汇总`（标题、筛选条件、状态/类型计数、
   生成时间、图例）。
4. **HTML**：单文件独立响应式文档（内联 CSS、无外部资源），solid-glass 玻璃卡片、
   统计摘要、筛选条件、线索卡（个人留言/画像、企业部门/痛点/人审/期望）、打印样式；
   桌面多列、平板/移动端单列。
5. **PDF / PNG**：Go 原生矢量排版（`tdewolff/canvas` + 内嵌 Noto Sans SC 子集字体），
   与 HTML 同一视觉语言。PDF 为 A4 多页矢量文件（文内文本可检索/可复制，页眉页脚与
   页码）。PNG 为 iPad 标准长图（768pt 逻辑宽、2x → 1536px 像素宽，平板两列卡片），
   按带状（band）流式栅格化 + 流式 PNG 写出，控制服务端 48MiB 内存约束。
6. **订阅邮件 HTML 模板**：新表单通知与 contact@ 外部来信转发在保留现有纯文本正文
   （兼容与降级）的同时，新增 email-safe 的 solid-glass HTML 正文（table 布局、内联
   样式、无 CSS 变量/无 backdrop-filter、CJK 系统字体栈，客户端暗色偏好下仍可读）。
7. **Web 控制台导出菜单**：列表头与选择模式的导出按钮改为格式菜单（CSV / XLSX /
   HTML / PDF / PNG），显示当前计数或已选计数，0 条禁用；导出复用现有 Blob 下载与
   401/错误处理。
8. **验证与证据**：单测覆盖各格式二进制/文本契约与安全转义；使用生产线索快照生成
   HTML/PDF/PNG/XLSX 实物，经视觉复核与三轴（安全/功能/视觉）独立审查；
   OpenAPI/CLI 生成表同步（新增 `format` 查询参数）。

## Non-goals

- 不改变 CSV 18 列契约与现有筛选语义。
- 不引入 Node/浏览器渲染依赖（生产镜像保持 distroless、无 node/pnpm）。
- 不做导出任务队列/异步任务；同步生成（PNG/PDF 在 100 条以内秒级），沿用请求限流与
  过滤条件。
- 不改联系线索数据模型与权限模型。

## Impact

- Affected specs: `contact-hub`（多格式导出、邮件模板）
- Affected code: `server/internal/contact/export/**`、`server/internal/contact/{contact.go,mailer.go,inbound.go,mailer_test.go,inbound_test.go}`、
  `server/internal/httpapi/contact.go`、`server/api/openapi.json`、`cli/internal/cmd/operations_generated.go`、
  `apps/web/src/routes/contact-page.tsx`、`apps/web/src/lib/contact-api.ts`、`apps/web/src/routes/contact-page.test.tsx`
