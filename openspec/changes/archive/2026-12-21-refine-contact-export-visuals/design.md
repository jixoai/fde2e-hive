# Design: refine-contact-export-visuals

## 1. HTML：直接采用 solid-glass daylight 令牌

导出的 `<style>` 内联 `solid-glass.css` 的 daylight 变量（`--background`、`--card`、
`--popover`、`--glass-rim`、`--glass-edge`、`--glass-shade`、`--brand` 等），以及
`.bg-card` / `.bg-popover` 的 shadow 组合。页面底光使用同一组
`--light-1/2/3` radial-gradient。这样导出的玻璃面与 Web 控制台是同一套值，
而不是一张近似色板。

卡片仍是 `--card` 面 + `border-radius` + 内 rim + 外 hairline + 下方 shade；
不再给卡片加 `border`。内部小面（message well / stat tile）只使用
`--popover` 填充与一条顶部 rim，不画四周描边；badge / chip 用 tone 的 soft 底色，
不再画 line 色描边。卡片脚去掉 `border-top`，改用留白区分。

## 2. HTML：瀑布流

```css
.masonry { columns: 3 320px; column-gap: 16px; column-fill: balance; }
.card    { display: inline-block; width: 100%; margin: 0 0 16px;
           break-inside: avoid; }
@media (max-width: 720px) { .masonry { columns: 1; } }
@media print { .masonry { columns: 1; } }
```

`columns: 3 320px` 在 1120px 容器上得到 3 列、1024px 上 2 列、手机 1 列；
`inline-block + width:100%` 避免多列布局把卡片从中间折断。代价是阅读顺序变为
「先列后行」，对线索清单可接受；换来的是一列填满再进下一列的真正瀑布。

## 3. 内容收敛

- 个人线索：`ProfileEntries()` 为空时不渲染「画像」区块，也不再输出
  「未填写公司 / 职务 / 行业画像」。
- 企业线索：`Depts` 为空时不渲染「部门结构」；`Pains` 为空时不渲染「繁琐任务」。
- meta 行固定为「联系方式 · 行业 · 时间」；来源只在卡片脚出现一次。
- 有内容才渲染 `<dl class="facts">`、chips 容器与 well。

## 4. PDF / PNG

`buildLeadBlocks` 与 HTML 共享上面的内容规则。卡片边缘统一为：
外 `edge` 发丝 + 内 `card` 面 + 顶部 `rim` + 底部 `shade`；去掉卡片脚
`opLine`。PNG 页头内容按 `pad + panePad` 定位（原实现少加了一个 `pad`，
内容比面板左移 12pt）。

## 5. 页面来源标签

`PageSourceLabel(openB string) string` 解析 `;` 分隔的 key=value：

| openB | 标签 |
|---|---|
| `page=contact-personal;mode=personal;t=…` | `联系页 · 个人版` |
| `page=contact-v3;qs=12;t=…` | `联系页 v3 · 12 问` |
| `page=contact` | `联系页` |
| 空 | `—` |
| 未知 page | 原 `page` 值（忽略 `t`/`mode` 等追踪参数） |

XLSX 的「页面来源」列与订阅邮件纯文本的「页面来源」行使用该函数；CSV 的
`openB` 列保持原始值，CSV 契约零变化。

## 6. 验证

- HTML：3/2/1 宽度截图，瀑布列高接近、无整行空洞；打印样式单列。
- PDF：每页卡片完整、无脚部分隔线、无空占位；`pdftotext` 仍可提取。
- PNG：1536px 宽、页头左右内边距相等、双列瀑布。
- XLSX：页面来源列为「联系页 · 个人版」/「联系页 v3 · 12 问」，不是 `page=…`。
- `go test ./internal/contact/...`、`go vet`、相关 OpenSpec 校验。
