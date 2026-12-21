# contact-hub Specification (delta: refine-contact-export-visuals)

## MODIFIED Requirements

### Requirement: 美化导出必须遵循 solid-glass 设计语言

HTML / PDF / PNG / 邮件 HTML MUST 共享同一套取自 `apps/web/vendor/solid-glass.css`
的令牌（背景、玻璃面板 rim/hairline/shade、品牌 teal、warning/success/info/neutral
状态色族），MUST NOT 使用未转义的用户输入构造 HTML。HTML 文档 MUST 内联样式且不依赖
外部资源；MUST 在桌面、平板与移动宽度下可用，并 MUST 使用多列瀑布布局（桌面 3 列、
平板 2 列、手机 1 列）填充卡片高度差，MUST NOT 用等高行网格留下整行空白。导出的卡片
与内部小面 MUST 遵循 solid-glass「完成面在边缘」的材质（rim + hairline + shade），
MUST NOT 给 stat / badge / chip / message / 卡片脚叠加无语义的边框或分隔线；没有内容的
画像 / 部门 / 痛点区块 MUST 省略，来源等重复元信息 MUST 只出现一次。XLSX
「页面来源」MUST 输出人类可读标签（如「联系页 · 个人版」「联系页 v3 · 12 问」），
MUST NOT 输出原始 `page=…;t=…` 追踪串；CSV 的 `openB` 原始列契约 MUST 保持不变。
PDF MUST 内嵌中文字体并输出可检索文本。PNG MUST 按 Pad 标准出图（768pt 逻辑宽 × 2x =
1536px 宽，平板两列、长图），栅格化 MUST 采用分带流式写出以控制内存。

#### Scenario: 真实数据排版

- **WHEN** 使用生产线索（含个人留言/画像、企业 12 问摘要、多部门与痛点、超长文本）
  生成 HTML / PDF / PNG
- **THEN** 中文字符无缺字/乱码；长文本自动换行不溢出卡片；状态徽章颜色与语义一致；
  PDF 文本层可被 `pdftotext` 提取；PNG 尺寸为 1536×N 且明暗对比符合浅色文档

#### Scenario: 瀑布布局与去噪

- **WHEN** 同一批线索同时包含短留言卡片与 12 问企业长卡片
- **THEN** HTML 在桌面/平板/手机分别呈现 3/2/1 列瀑布，短卡片下方不出现整行空白；
  空画像、空部门、空痛点区块不输出；卡片脚不再出现分隔线，来源只出现一次

#### Scenario: 页面来源可读

- **WHEN** 线索的 `openB` 为 `page=contact-personal;mode=personal;t=…`
  或 `page=contact-v3;qs=12;t=…`
- **THEN** XLSX「页面来源」与订阅邮件纯文本显示「联系页 · 个人版」/「联系页 v3 · 12 问」，
  不出现 `page=`、`mode=`、`t=`；CSV 的 `openB` 列仍保持原始值

#### Scenario: 恶意输入不逃逸

- **WHEN** 线索字段包含 `<script>`、`</td>`、引号与表情符号
- **THEN** HTML 中只作为文本出现（转义），PDF/PNG 按字面渲染，不产生脚本或结构破坏
