# refine-contact-export-visuals — Tasks

## 0. 规格

- [x] 0.1 proposal / design / specs 增量落盘
- [x] 0.2 `openspec validate refine-contact-export-visuals --strict` 通过

## 1. HTML

- [x] 1.1 内联 solid-glass daylight 令牌 + 玻璃 shadow 组合
- [x] 1.2 `grid` 改 CSS multi-column 瀑布（3/2/1，打印单列）
- [x] 1.3 去 stat/badge/chip/message/card-foot 多余描边与分隔线
- [x] 1.4 空画像/部门/痛点不渲染；meta 去重复来源

## 2. PDF / PNG

- [x] 2.1 卡片边缘材质统一（edge + card + rim + shade）
- [x] 2.2 去卡片脚分隔线、去空占位、meta 去重复来源
- [x] 2.3 修 PNG 页头内容相对面板的左偏移

## 3. XLSX / 邮件

- [x] 3.1 `PageSourceLabel` 人类可读标签
- [x] 3.2 XLSX「页面来源」使用标签；CSV 原始 `openB` 不变
- [x] 3.3 邮件纯文本「页面来源」使用标签

## 4. 验证

- [x] 4.1 单测：页面来源标签、HTML 瀑布/无空占位、XLSX 标签、PDF/PNG 既有契约
- [x] 4.2 重渲染 QA 快照：HTML 1440/1024/768/390、PDF 页、PNG 顶/底
- [x] 4.3 `go test ./internal/contact/...` + `go vet`
- [x] 4.4 提交 / PR / 部署 / 生产复验
