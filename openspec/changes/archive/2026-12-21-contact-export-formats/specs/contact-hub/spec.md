# contact-hub Specification (delta: contact-export-formats)

## ADDED Requirements

### Requirement: 联系线索必须支持多格式导出

`GET /api/admin/contact/export` SHALL 接受 `format` 查询参数，取值
`csv|xlsx|html|pdf|png`（缺省 `csv`）。所有格式 MUST 复用既有
`status/type/q/ids` 过滤、`contact:read` 能力门与 `Cache-Control: no-store`；
非法 format MUST 返回 400 `E_VALIDATION`。导出 MUST 响应
`Content-Disposition: attachment` 且文件名形如 `fde2e-leads-<UTC日期>.<ext>`。
`csv` SHALL 保持 18 列、UTF-8 BOM、CRLF、公式中和契约零变化。导出 MUST 有单次行数
上限（PNG 120、PDF 300、CSV/XLSX/HTML 5000）；超出 MUST 在渲染前返回 400
`E_VALIDATION` 并提示缩小筛选，MUST NOT 在进程内展开无界文档。

#### Scenario: 超出格式行数上限

- **WHEN** 当前筛选命中 301 条，管理员请求 `format=pdf`
- **THEN** 返回 400 `E_VALIDATION`，提示 pdf 单次最多 300 条；不返回部分文件

#### Scenario: 按筛选导出多种格式

- **WHEN** 管理员选择类型=个人、状态=未处理后依次以 `format=csv|xlsx|html|pdf|png` 导出
- **THEN** 每次响应只包含命中筛选的线索；CSV 仍为 18 列契约；XLSX 可被 Excel 打开；
  HTML 为单文件完整文档；PDF 为有效 `%PDF-` 多页矢量文档；PNG 为有效 PNG（宽 1536px）

#### Scenario: 非法格式被拒

- **WHEN** 请求 `format=docx`
- **THEN** 400 `E_VALIDATION`，响应体为 Hive 错误信封，不返回文件内容

### Requirement: 美化导出必须遵循 solid-glass 设计语言

HTML / PDF / PNG / 邮件 HTML MUST 共享同一套取自 `apps/web/vendor/solid-glass.css`
的令牌（背景、玻璃面板 rim/hairline/shade、品牌 teal、warning/success/info/neutral
状态色族），MUST NOT 使用未转义的用户输入构造 HTML。HTML 文档 MUST 内联样式且不依赖
外部资源；MUST 在桌面、平板与移动宽度下可用。PDF MUST 内嵌中文字体并输出可检索文本。
PNG MUST 按 Pad 标准出图（768pt 逻辑宽 × 2x = 1536px 宽，平板两列、长图），栅格化
MUST 采用分带流式写出以控制内存。

#### Scenario: 真实数据排版

- **WHEN** 使用生产线索（含个人留言/画像、企业 12 问摘要、多部门与痛点、超长文本）
  生成 HTML / PDF / PNG
- **THEN** 中文字符无缺字/乱码；长文本自动换行不溢出卡片；状态徽章颜色与语义一致；
  PDF 文本层可被 `pdftotext` 提取；PNG 尺寸为 1536×N 且明暗对比符合浅色文档

#### Scenario: 恶意输入不逃逸

- **WHEN** 线索字段包含 `<script>`、`</td>`、引号与表情符号
- **THEN** HTML 中只作为文本出现（转义），PDF/PNG 按字面渲染，不产生脚本或结构破坏

### Requirement: 订阅邮件必须使用统一的 solid-glass HTML 模板

新表单通知与 contact@ 外部来信转发的订阅邮件 MUST 同时提供纯文本正文（保持既有
文本契约，作为降级）与 HTML 正文（`multipart/alternative`）。HTML MUST 为 email-safe：
table 布局、内联样式、无 CSS 变量、无外部资源、CJK 系统字体栈；视觉与导出一致
（solid-glass 面板、品牌 teal 强调、状态徽章）。发件人、主题前缀、收件人集合、
幂等键与重试语义 MUST NOT 改变。

#### Scenario: 新表单通知

- **WHEN** 新线索入库并投递给活跃订阅邮箱
- **THEN** 发出 `text/plain` + `text/html` 双正文邮件；HTML 含线索类型、标题（公司/昵称）、
  联系方式、留言或企业诊断、画像/部门/痛点等原始字段；纯文本仍包含既有全部字段

#### Scenario: 外部来信转发

- **WHEN** contact@ 收到非订阅地址的新邮件并转发给订阅邮箱
- **THEN** 转发副本含 HTML 版本（sourc 发件人/主题/收到时间与正文），原始正文中的
  标签被转义为文本；纯文本转发内容保持既有结构
