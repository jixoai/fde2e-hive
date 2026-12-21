# contact-export-formats — Tasks

## 0. 规格与设计

- [x] 0.1 proposal / design / specs 增量落盘（对齐 solid-glass 令牌与 Owner 要求）
- [x] 0.2 `openspec validate contact-export-formats --strict` 通过

## 1. 共享模型与令牌

- [x] 1.1 `server/internal/contact/export` 包：solid-glass 调色板（light/dark 令牌）
- [x] 1.2 `Lead` 展示模型与 `contact.Submission` 适配（个人/企业、历史 jsonb 兼容）
- [x] 1.3 状态/类型/来源标签与 tone 映射（与 Web `CONTACT_STATUS_META` 对齐）

## 2. 格式导出

- [x] 2.1 XLSX（excelize）：`线索` + `汇总` 双 sheet、样式/冻结/筛选/列宽/换行/状态色
- [x] 2.2 HTML：单文件响应式 solid-glass 文档、打印样式、全字段转义
- [x] 2.3 PDF：canvas A4 矢量多页 + 内嵌 Noto Sans SC + 页脚页码
- [x] 2.4 PNG：canvas Pad 标准（768pt×2x=1536px 宽，两列长图）+ 分带流式栅格化 + 流式 PNG 编码
- [x] 2.5 内嵌字体（NotoSansSC Regular/Bold + OFL）与体积/内存约束验证

## 3. 订阅邮件模板

- [x] 3.1 新表单通知：text + email-safe solid-glass HTML（保留纯文本契约）
- [x] 3.2 contact@ 外部来信转发：text + 同语言 HTML（转义原文）
- [x] 3.3 `webmail.SendRequest` 同时传 Text/HTML，幂等键与重试语义不变

## 4. HTTP / 契约 / CLI

- [x] 4.1 `/api/admin/contact/export` 支持 `format`，头/文件名/非法格式 400
- [x] 4.2 `hive spec emit` + `spec check` + `hive gen`（`format` 参数进入 OpenAPI/生成表）
- [x] 4.3 HTTP 契约测试：五格式响应头、CSV 契约不变、非法 format

## 5. Web 控制台

- [x] 5.1 `contactApi.exportSubmissions(format, params)` + 文件名解析
- [x] 5.2 导出格式菜单（列表头/选择模式），计数与禁用态、toast
- [x] 5.3 页面测试：菜单选择各格式发对应 `format`，选中导出带 ids；typecheck/build

## 6. 验证与交付

- [x] 6.1 Go 单测：HTML 转义、XLSX 结构、PDF 文本层、PNG 尺寸、邮件双正文
- [x] 6.2 生产快照实物渲染（HTML/PDF/PNG/XLSX）与视觉复核迭代
- [x] 6.3 全量门禁：`go test ./...`、`pnpm test`、`typecheck`、`build`、`lint:cli`、`lint`
- [ ] 6.4 独立子代理三轴审查（安全/功能/视觉），P0/P1 清零
- [ ] 6.5 提交、推送、PR；合并后部署生产并复验；归档 change

## 审查门禁

- [ ] A 安全：HTML/邮件转义、资源耗尽（大 ids/大 PNG）、鉴权/过滤绕过、临时文件
- [ ] B 功能：五格式契约、筛选一致性、邮件双正文与幂等
- [ ] C 视觉：真实数据 HTML/PDF/PNG/邮件在桌面/平板/移动与暗色客户端下的呈现
- [ ] P0/P1 清零；P2 记录去向
- [ ] 缺陷分级表回填
