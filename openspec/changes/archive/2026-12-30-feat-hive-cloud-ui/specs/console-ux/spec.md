# console-ux Specification (delta: feat-hive-cloud-ui)

## ADDED Requirements

### Requirement: 阿里云 RAM 与短信服务分层作业台

控制台 `/aliyun-ram` 与 `/sms` SHALL 按 `design/hive-cloud` 设计物重组：RAM 为统一凭据池
（主表含使用情况聚合 `短信通道 N` / `域名通道 N` 并可跳转对应页面；侧栏展示「服务绑定」与
「最近凭据测试」聚合），短信为频道运营台（频道切换器 + 快照事实行 + 可溯源统计卡 + Tabs；通道卡片展示绑定 RAM 块并
可跳转 `/aliyun-ram`）。两页 MUST 使用 shadcn 官方件与 solid-glass 令牌，MUST 删除功能说明长文案，
MUST 覆盖加载/空/错误/权限不足/成功五态与移动端卡片化，MUST 通过 `can(x)` 能力门。

#### Scenario: RAM 使用情况回链
- GIVEN RAM 账户被 1 个短信通道与 1 个域名通道绑定
- WHEN 打开 `/aliyun-ram`
- THEN 该行的使用情况显示「短信通道 1 · 域名通道 1」，点击可导航到 `/sms` 或 `/domains`。

#### Scenario: 短信通道查看 RAM 账户
- GIVEN 短信通道绑定某 RAM 账户且当前为 admin
- WHEN 查看通道卡片并点击「查看 RAM 账户」
- THEN 导航到 `/aliyun-ram`；非 admin 不显示该链接。

#### Scenario: 统计卡可溯源（SMS 样板）
- GIVEN `/sms` 频道数据来自 `GET /api/sms/usage?bucket=day` 的 `series`
- WHEN 渲染短信频道台
- THEN 只展示 1 张可溯源统计卡「近 7 天发送」（汇总 + 7 天迷你堆叠柱状图；点击展开只读详情对话框：完整 7 天图表 + 按天明细表）；启用通道/待审核作为快照事实行呈现而非统计卡片；后端无 `series` 时不渲染统计卡（详见 `feat-hive-sms-usage-series` 与 `stats-cards.md`）。

#### Scenario: RAM 删除保护
- GIVEN RAM 账户仍被通道绑定
- WHEN 打开删除确认对话框
- THEN 显示绑定原因并禁用删除按钮；未被绑定的账户可确认删除。

### Requirement: 云服务导航归组

管理端（hive）侧栏导航 SHALL 将「短信服务」「阿里云 RAM」「域名管理」统一放在「应用」组，
顺序为短信服务 → 阿里云 RAM → 域名管理，并保持各自能力门（`sms:read` / admin / `domains:read`）；
用户端（accounts）扁平导航保持按 `domains:read` 显示「域名管理」。

#### Scenario: 三页同组
- GIVEN admin 账号
- WHEN 渲染管理端侧栏导航
- THEN 「应用」组依次相邻出现短信服务、阿里云 RAM、域名管理（域名管理不再位于应用目录之后）；
  用户端非 admin 按 `domains:read` 显隐域名管理。
