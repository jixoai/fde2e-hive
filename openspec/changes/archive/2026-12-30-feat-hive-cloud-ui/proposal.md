# Proposal: feat-hive-cloud-ui

## Why

`design/hive-cloud` 已产出「短信服务 / 阿里云 RAM / 域名管理」三页的「分层作业台」设计稿
（3 页 + 五态 + 43 张截图 + 删除测试审查），但 `apps/web` 的生产页面仍是设计前的旧版：
RAM 与短信是孤立 CRUD 页、首屏说明文字过多、通道与 RAM 账户之间没有互链；域名管理在导航里
也不与短信/RAM 成组。本次先把 `/aliyun-ram` 与 `/sms` 按设计稿落成生产代码并归组导航，
域名页由并行 lane（`feat-hive-cloud-domains-ui`）按同一设计体系实现。

## What Changes

1. **阿里云 RAM `/aliyun-ram`**（凭据池）：主表（名称/描述、AccessKeyId 掩码、状态、使用情况聚合
   可点击跳转 `/sms` 或 `/domains`、最近检测、操作）+ 右侧「服务绑定」「最近凭据测试」聚合卡；
   新增/编辑对话框按字段分组（「更换 AccessKey」折叠区）；删除保护（被绑定账户删除时展示原因）；
   五态与移动卡片；移除页头/卡片/字段说明长文案（删除测试）。
2. **短信服务 `/sms`**（频道运营台）：频道切换器（含我的角色）+ 4 张 KPI 卡（启用通道 / 待审核 /
   近 7 天发送 / 已送达率，由现有接口数据推导；**后续按统计规范（Owner 2026-12-30）由 `feat-hive-sms-usage-series` 改为 1 张可溯源统计卡 + 快照事实行**）+ Tabs（模板/通道/签名/成员/记录/用量）；
   通道卡片含绑定 RAM 块（名称/掩码/状态/「查看 RAM 账户」，仅 admin 显示链接）与区域/Endpoint/
   默认签名/优先级；发送/审核/模板/签名/通道/成员等既有功能保留；五态与移动卡片。
3. **导航归组**：`/domains` 与 `/sms`、`/aliyun-ram` 统一归入「应用」组，顺序
   短信服务 → 阿里云 RAM → 域名管理；更新 `nav-items` 与相关测试、`nav-capability` spec。
4. **文案与结构**：删除说明文字（删除测试）；低频配置渐进披露（Endpoint/区域/请求幂等 id/更换
   AccessKey 折叠或对话框）；使用 shadcn 官方件 + solid-glass 令牌 + lucide 单色，能力门 `can(x)`。
5. **测试**：更新 `aliyun-ram-page.test.tsx`、`sms-page.test.tsx`、`nav-items.test.ts`、`app-shell.test.tsx`
   （如受导航影响）；截图脚本对齐新结构。

## Impact

- 前端：`apps/web/src/routes/{aliyun-ram,sms}-page.tsx` 及其测试、`components/blocks/nav-items.ts`
  及测试、`tools/screenshot-{aliyun-ram,sms}.mjs`。
- 不改服务端/CLI 契约（沿用现有 API）。

## Non-Goals

- 不复制 `design/hive-cloud/*.html` 的 CSS/JS；不新增手写仿制 UI 组件。
- 不做域名页 `/domains`（由 `feat-hive-cloud-domains-ui` 负责）。
- 不实现后端 KPI 聚合接口（由现有 hooks 数据推导；无法精确则降级展示）。
