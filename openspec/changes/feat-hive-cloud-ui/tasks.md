# Tasks

- [x] 1.1 `/aliyun-ram` 凭据池重组：主表 + 使用情况聚合跳转 + 服务绑定/最近凭据测试聚合卡 + 对话框分组 + 删除保护 + 五态 + 移动卡片；单测更新。
- [x] 1.2 `/sms` 频道运营台重组：频道切换器 + KPI + Tabs；通道卡片含 RAM 块与回链；模板/签名/通道/成员/记录/用量功能保留；单测更新。
- [x] 1.3 导航归组：`/domains` 移入「应用」组（短信服务 → 阿里云 RAM → 域名管理），更新 `nav-items` 测试与 `nav-capability` spec delta。
- [x] 1.4 删除测试文案清理；使用 shadcn 官方件 + 令牌 + lucide 单色；`can(x)` 能力门；移动 390 卡片化。
- [x] 1.5 截图脚本 `tools/screenshot-{aliyun-ram,sms}.mjs` 对齐新结构并跑通 mock 截图。
- [x] 1.6 单测（aliyun-ram/sms/nav-items/app-shell 相关）、typecheck、lint 通过；OpenSpec 校验；提交。

- [x] 1.8 统计展示规范落地（Owner 2026-12-30）：`feat-hive-sms-usage-series` 拆分承载 usage `bucket=day` 时序 + `ChartStatCard`（迷你图 + 点击展开按天明细）；本 change 的「4 张 KPI 卡」改为 1 张可溯源统计卡 + 快照事实行（启用通道/待审核）。
- [x] 1.7 复核 delta 修复（P1-2 全局能力角色文案 / P1-3 用量失败含 deliveryFailed / P2-1 403 页头与 RAM 动作 / P2-2 RAM 权限态 / P2-3 双栏 xl 断点 / P2-4 送达构成 / P2-5 记录搜索筛选分页 / P2-6 切模板清参数 / P2-9 admin 分支测试与截图身份 / P2-11 跨入口 RAM 链接 / P2-13 行操作 aria-label 与加载骨架 status / P2-15 启用通道「全部可用」；`SmsTemplate.status` 补 submitted/rejected；`confirmDisabled` 单测）。
