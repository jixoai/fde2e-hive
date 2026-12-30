# Proposal: feat-hive-cloud-domains-ui

## Why

按 `design/hive-cloud` 设计物，域名管理页 `/domains` 需要从「单卡片 + 两张平铺表」重组为
DNS 控制台：通道上下文条 → 左域名列表 → 右解析记录工作台（搜索 + 类型筛选 + 新建/编辑/删除）。
真实数据验收还发现两个缺陷：长 TXT 记录值溢出覆盖线路/TTL/状态列；TTL 输入框未约束 600–86400。

## What Changes

1. `/domains` 结构：顶部通道上下文条（通道选择器 + 绑定 RAM 掩码 + 通道状态 + 测试/编辑/新建）→
   两栏工作台（左域名列表：搜索/分页/选中；右解析记录：搜索 + 类型筛选 chips + 表格/移动卡片 +
   新建/编辑/删除）；无记录域名展示引导式空态；五态与移动 390 卡片化。
2. 长值不溢出：记录值列在限定宽度内换行/截断，不覆盖线路/TTL/优先级/状态/操作列，1440 页面无横向溢出。
3. 表单约束：记录 TTL 输入 min=600 / max=86400，越界字段级校验提示；表单与服务端校验一致。
4. 删除测试文案清理；使用 shadcn 官方件 + solid-glass 令牌 + lucide 单色；`can("domains:read/write")`。
5. 测试：更新 `domains-page.test.tsx`（含长值列与 TTL 校验用例）、`tools/screenshot-domains.mjs` 对齐新结构。

## Impact

- 前端：`apps/web/src/routes/domains-page.tsx`、`domains-page.test.tsx`、`tools/screenshot-domains.mjs`
  （必要时 `lib/domains-*` 仅做向后兼容的展示辅助，不改 API 契约）。
- 不改服务端/CLI。

## Non-Goals

- 不负责 `/aliyun-ram` 与 `/sms` 页面（由 `feat-hive-cloud-ui` 负责）；不改导航（由 `feat-hive-cloud-ui` 移动）。
- 不新增 DNS 写操作或本地缓存；AliDNS 实时读写语义不变。
