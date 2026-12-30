# Hive 云服务三页重组设计 · Brief

> 来源：Owner 任务说明 + `design` skill REDESIGN 路由 + `fde2e-frontend-standards`（OpenDesign 设计优先）。
> 交付：`design/hive-cloud/`（设计物；不改 `apps/web` 生产代码）。

## 目标

把「短信服务 / 阿里云 RAM / 域名管理」从三个孤立 CRUD 页重组成一组**像产品的分层作业台**：RAM = 通用凭据池，短信 = 频道运营台，域名 = DNS 控制台；三页通过「绑定 RAM 账户」互相可达（RAM 行展示被短信/域名使用的聚合并可跳转；短信/域名通道卡片展示绑定账户掩码并可回链 RAM）。

## 边界

### Preserved

- Hive 壳层：侧栏（总览/接入/应用/业务/账户/管理）、顶栏（作用域/搜索/通知/账户）、面包屑、内容栅格。
- solid-glass 暗色材质与 `glass.css` 令牌（`--background oklch(0.16 0 0)`、`--card`、`--popover`、`--brand oklch(0.78 0.13 166)`、语义色族）。
- 领域事实：
  - RAM：只含 名称/描述/AccessKeyId(掩码)/状态/使用情况（`usedBy`）/最近检测；无 region/endpoint；测试 = 阿里云 STS `GetCallerIdentity`；admin-only。
  - 短信：分组（频道）→ 通道（绑定 RAM + 自有 `region/endpoint/config.defaultSignName`）、签名、模板、发送、记录、用量；权限只由能力 `sms:read/send/write/admin` 决定（无分组成员/角色）；模板/签名审核归阿里云（本地草稿 `draft` → 提交 `submitted` → 同步 `approved/rejected/disabled`）；五态 + 移动卡片。
  - 域名：域名通道（绑定 RAM + endpoint/状态/优先级）→ 域名列表 → 解析记录（RR/类型/值/线路/TTL/优先级/状态）；`domains:read/write` 能力门。
- 五态（加载/空/错误/权限不足/成功）、删除确认与删除保护、移动 390 卡片化。

### Open to change

- 信息架构、区块顺序、层级、主操作位置、列顺序。
- 应用组导航并列三页并互跳（域名管理 `NetworkIcon` + `domains:read`）。
- 低频参数渐进披露（Endpoint/区域/幂等 id/更换 AccessKey 进 `details` 折叠或对话框）。
- 界面文案（删除测试）、toast、响应式断点（<1024 卡片化；768–1023 保边距；1024–1179 域名工作台单列）。

### Weakness（原基线）

1. 三页互相孤岛：RAM 看不到被域名使用；通道不能回到 RAM。
2. 首屏被 2–3 行功能说明与已过时的区域/Endpoint 字段淹没。
3. 长表无主次聚合：短信缺频道概览统计（可溯源）；域名缺通道上下文条、筛选与引导式空态。

### Direction

单一完整方向「分层作业台」：

- **RAM 凭据池**：凭据池表（名称/描述 · AccessKeyId · 状态 · 使用情况 · 最近检测 · 操作），使用情况单元为 `短信通道 N` / `域名通道 N`；右侧「服务绑定」「最近凭据测试」聚合卡。
- **短信频道运营台**：频道切换器（仅频道名）+ 同行快照事实行（启用通道 / 待审核 = draft+submitted，非卡片）→ 可溯源统计卡「近 7 天发送」（汇总 + 7 天迷你堆叠柱状图，点击展开只读详情对话框：完整图表 + 按天明细；数据来自 `GET /api/sms/usage?bucket=day`）→ Tabs（模板/通道/签名/记录/用量）；模板/签名 tab 顶部「从阿里云同步」，行内按状态给「提交审核」/「同步状态」/「删除」；通道卡片含 RAM 块（名称/掩码/状态/查看 RAM）与区域/Endpoint/默认签名/优先级。
- **域名 DNS 控制台**：通道上下文条（通道选择 + 绑定 RAM 掩码 + 状态 + 测试/编辑/新建）→ 左域名列表（搜索/分页/选中）→ 右解析记录（搜索 + 类型 chips + 表格/卡片 + 新建/编辑/删除）。

## 状态与宽度

- 五态：加载（骨架 + Loading 锁）/ 空（引导式，含下一步）/ 错误（人话 + 重试 + 技术详情折叠）/ 权限不足（缺什么能力 + 如何获取）/ 成功（toast + 行内状态/下一步）。
- 宽度：1440 桌面、390 移动；1024/768 亦通过 audit（见 README §6）。

## 约束

- 组件唯一来源 shadcn 官方件（组合），禁手写仿制；图标 lucide 单色；颜色仅来自 `design-system.md`。
- 界面禁说明文字：逐句过删除测试。
- 能力门 `can(...)` / `CapabilityGate`；禁 `accountType` 身份枚举。
- 交付 standalone HTML（`file://` 可开、`<html data-zcode-design>`、内联 CSS/JS、无外部资源、无 emoji、无 console error）。
