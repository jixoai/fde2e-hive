# Tasks

- [x] 1.1 `/domains` 通道上下文条 + 双栏工作台（域名列表 + 记录面板 + 类型筛选 chips + 空态）重组。
- [x] 1.2 长 TXT/长值列不溢出（固定列宽/换行/截断），1440 无横向溢出；移动端卡片化。
- [x] 1.3 记录表单 TTL 600–86400 字段级校验与输入约束；通道/RAM 回链（admin 显示）。
- [x] 1.4 删除说明文字（删除测试）；shadcn 官方件 + 令牌 + lucide 单色；`can(...)` 能力门；五态。
- [x] 1.5 `domains-page.test.tsx` 更新（含长值列结构与 TTL 越界校验）；typecheck/lint 通过。
- [x] 1.6 `tools/screenshot-domains.mjs` 对齐新 DOM 并跑通 mock 截图；OpenSpec 校验；提交。

## 2. 独立复核修复（rebase 后）

- [x] 2.1 移动端域名卡片「查看记录」及所有移动卡片操作按钮补 44px 触控类并恢复 390 触控用例。
- [x] 2.2 编辑历史 TTL<600 记录不再锁死：TTL 未改省略 `ttl`，显式改动才按 600–86400 校验；补 PUT 提交体用例。
- [x] 2.3 通道对话框 RAM 字段补 `FieldError` 与非 admin 空 RAM `FieldDescription` 引导；补非 admin 空 RAM 用例。
- [x] 2.4 「管理 RAM 账户」按入口渲染（hive→`/aliyun-ram`，accounts→hive 域 `/aliyun-ram`）；双入口用例。
- [x] 2.5 停用通道点刷新不请求 `/api/domains`；页头无可用通道时不显示域名计数；切换通道不串用旧域名。
- [x] 2.6 补测试缺口：通道创建 POST、记录 PUT、403 权限态、分页翻页、TTL 空/NaN/小数、双入口通道切换。
- [x] 2.7 `tools/screenshot-domains.mjs` manifest 使用真实访问路径 `/domains`，状态另字段说明。
