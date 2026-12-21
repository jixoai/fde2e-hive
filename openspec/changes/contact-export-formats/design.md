# Design: contact-export-formats

## 1. 视觉基座（solid-glass，取自 apps/web/vendor/solid-glass.css）

导出与邮件共用「日光」面板（文档交付以浅色可打印为默认）：

| 令牌 | 值 | 用途 |
|---|---|---|
| bg | `#e4e6eb` | 页面底 |
| panel | `#ebedf2` | 外层面板 |
| card | `#eff1f5` | 玻璃卡片面（合成后实色） |
| popover | `#f9fafc` | 高亮面/输入底 |
| rim | `#fdfdfe` | 顶部内高光 |
| edge | `#c3c6cb` | 外发丝线 |
| shade | `#d5d8dc` | 卡片底部阴影（模拟） |
| ink / muted / subtle | `#0d0d0d` / `#5b5b5b` / `#868686` | 正文/次要/弱提示 |
| brand / brand-strong | `#2eb184` / `#1e7e5e` | 强调/链接/品牌条 |
| warning / success / info / neutral | `#844c00` / `#197037` / `#0057b7` / `#5b5b5b` | 状态文字 |
| warning-soft / success-soft / info-soft / neutral-soft | `#ffeac4` / `#d7f4dc` / `#daedff` / `#e1e3e8` | 状态徽章底 |
| warning-line / success-line / info-line / neutral-line | `#a76c12` / `#4a925c` / `#4384d5` / `#9a9a9a` | 状态徽章描边 |

玻璃卡片结构：面 `card` + 1px 顶部 `rim` 高光 + 1px `edge` 发丝线 + 底部 `shade`
轻阴影（PDF/PNG 用 1–2px 底部灰线与柔和双层描边模拟；HTML 用 box-shadow；邮件用
border + 顶部浅色边，因为多数邮件客户端丢弃 box-shadow）。

## 2. 统一展示模型

`export.Lead`：ID、类型（个人/企业）、来源（官网表单/邮件来信）、显示名（公司/昵称回退）、
状态（新/已跟进/已成交/归档 + tone）、行业、规模、联系人、联系方式、提交时间（本地
格式 + ISO）、留言/诊断摘要（openA/freeChat）、画像三项、关注话题、部门列表、痛点列表、
必须人审、期望。由 `contact.Submission` 派生；历史键 `departments` 作为 `depts` 回退。

## 3. 各格式

### XLSX（excelize）
- Sheet `线索`：表头与 18 列 CSV 语义对齐的字段（可读中文表头 + 稳定顺序），冻结首行、
  自动筛选、列宽与换行、表头深墨底白字、状态列按 tone 着色；数据行斑马纹。
- Sheet `汇总`：标题、生成时间、筛选条件、总数/个人/企业、按状态计数、颜色图例。

### HTML
- 单文件 `<!doctype html>` + `<style>` 内联（无外链）；`max-width:1120px` 容器；
  摘要卡（总数/个人/企业/状态）；线索网格 `repeat(auto-fill,minmax(320px,1fr))`
  （桌面 3 列 / 平板 2 列 / 手机 1 列）；每张玻璃卡：类型徽章 + 状态徽章、标题、联系行、
  留言/诊断块、信息网格、画像/部门/痛点/人审/期望；`@media print` 去阴影分页保护。
- 所有字段 `html.EscapeString`；`<style>` 不含用户输入。

### PDF（tdewolff/canvas，A4 210×297mm）
- 内嵌 Noto Sans SC Regular/Bold（`//go:embed`，OFL 随包）。
- 版式：封面头（品牌条 + 标题 + 日期 + 筛选 + 统计卡）→ 线索卡片流（跨页自动切分，
  卡片不拆页；超高单卡内部拆分）→ 页脚页码。
- 文本可检索：`pdftotext` 能提取中文；字体子集化减小体积。

### PNG（Pad 标准）
- 逻辑尺寸：768pt 宽（iPad 4:3 竖屏基准），2 列卡片，2x 密度 → 1536px 像素宽；
  边距 32pt，卡片间距 16pt。
- 渲染：`canvas` 布局 → 分带栅格化（每条带 512px 高），`image/png` 不可用于流式，
  自写 PNG 流式编码（IHDR + zlib IDAT + IEND，filter 0），内存 O(band)。
- 超过 200 条线索时返回 400 提示改用 HTML/PDF/CSV（或截断？→ 拒绝，避免无界）。
  高度上限 32760px（PNG 规范 31 bit）以内。

### 邮件 HTML
- 结构：`<table role="presentation" width="100%">` 外底 `#e4e6eb`；640px 内容列；
  玻璃卡 `#eff1f5` + `border:1px solid #c3c6cb` + `border-top:1px solid #fdfdfe`；
  品牌顶条 `#2eb184`；标题 18px/700；状态徽章 table 胶囊；字段行 label(宽 96px,
  muted) / value；留言块 `#f9fafc` 底；部门/痛点列表；页脚说明 + 查看链接。
- 纯文本保持原契约。`webmail.Send` 同时传 `Text` 与 `HTML`。
- 外部来信转发：原发件人/主题/时间块 + 正文 pre-wrap 转义卡片。

## 4. API 契约

```
GET /api/admin/contact/export?format=csv|xlsx|html|pdf|png&status=&type=&q=&ids=
Content-Type:
  csv  text/csv; charset=utf-8
  xlsx application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
  html text/html; charset=utf-8
  pdf  application/pdf
  png  image/png
文件名 fde2e-leads-YYYY-MM-DD.<ext>；Content-Disposition attachment
```

## 5. Web 控制台

- `contactApi.exportSubmissions(format, params)` 返回 `{ blob, filename }`（解析
  `Content-Disposition`）。
- 导出按钮打开 `DropdownMenu`（官方件）：CSV / XLSX / HTML / PDF / PNG；列表头按钮显示
  「导出 N 条」，选择模式显示「导出选中」；0 条/导出中禁用；成功 toast 带格式与条数。

## 6. 测试与证据

- Go 单测：XLSX（zip 结构/sheet 名/单元格值/样式存在）、HTML（转义/无脚本/关键字段/
  格式）、PDF（`%PDF-`、页数、pdftotext 可提取）、PNG（IHDR 尺寸 1536 宽、合法编码、
  样本像素明暗）、邮件（双正文、转义、纯文本契约不变）、HTTP 契约（format/头/文件名/
  非法 400）。
- 生产快照实物：`qa/contact-export-formats/` 生成 HTML/PDF/PNG/XLSX + 截图/渲染图，
  独立视觉审查。
