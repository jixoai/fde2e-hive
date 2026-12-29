# Tasks

- [x] 1.1 `/aliyun-ram` 凭据池重组：主表 + 使用情况聚合跳转 + 服务绑定/最近凭据测试聚合卡 + 对话框分组 + 删除保护 + 五态 + 移动卡片；单测更新。
- [x] 1.2 `/sms` 频道运营台重组：频道切换器 + KPI + Tabs；通道卡片含 RAM 块与回链；模板/签名/通道/成员/记录/用量功能保留；单测更新。
- [x] 1.3 导航归组：`/domains` 移入「应用」组（短信服务 → 阿里云 RAM → 域名管理），更新 `nav-items` 测试与 `nav-capability` spec delta。
- [x] 1.4 删除测试文案清理；使用 shadcn 官方件 + 令牌 + lucide 单色；`can(x)` 能力门；移动 390 卡片化。
- [x] 1.5 截图脚本 `tools/screenshot-{aliyun-ram,sms}.mjs` 对齐新结构并跑通 mock 截图。
- [x] 1.6 单测（aliyun-ram/sms/nav-items/app-shell 相关）、typecheck、lint 通过；OpenSpec 校验；提交。
