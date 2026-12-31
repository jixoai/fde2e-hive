# Hive 云服务三页重组设计（短信服务 / 阿里云 RAM / 域名管理）

> 归属：`refactor-hive-aliyun-ram-generic` + `feat-hive-domain-dns` 的设计物（OpenDesign/设计稿阶段）。
> 本目录是 **设计物**，不是生产 UI 代码；实现必须使用 shadcn 官方件 + solid-glass 令牌（`apps/web/src/glass.css` / `vendor/solid-glass.css`），禁止复制本目录 CSS 到 `apps/web`。
> 基线：`apps/web/src/routes/aliyun-ram-page.tsx`、`sms-page.tsx`、`/tmp/aliyun-ram-contract-v2.md` 域名管理契约。

## 1. 边界（Redesign 前置）

### Preserved（保留）

- Hive 品牌与壳层：`FDE2E Hive / 控制台` 侧栏（分组导航：总览/接入/应用/业务/账户/管理）、顶栏（作用域切换、搜索、通知、账户菜单）、面包屑、内容栅格（侧栏 288px、`max-w-page-wide`）。
- solid-glass 暗色材质与品牌 teal 令牌：`--background oklch(0.16 0 0)`、`--card oklch(0.31 0 0 / 46%)`、`--popover oklch(0.22 0 0 / 96%)`、`--brand oklch(0.78 0.13 166)`、语义色族 `success/warning/danger/info/neutral`（`glass.css` 暗色翻面）。
- 领域事实与字段：
  - RAM：`name/description/accessKeyIdMask/secretsConfigured/status/usedBy[{service,resource,count}]/usageCount/lastCheckedAt/lastCheckOk`；无 region/endpoint；测试=阿里云 STS GetCallerIdentity；admin-only。
  - 短信：分组（频道）→通道（绑定 RAM + 自有 `region/endpoint/config.defaultSignName`）、签名、模板、发送、记录、用量；权限只由显式能力决定：`sms:read`（查看）/`sms:send`（发送、消息状态同步）/`sms:write`（配置模板/签名、提交阿里云审核、从阿里云同步）/`sms:admin`（分组、通道、RAM 账户选项）；无分组成员/角色系统。模板与签名审核归阿里云：本地状态 `draft`（待提交草稿）/`submitted`（审核中）/`approved`（已通过）/`rejected`（已拒绝）/`disabled`（已停用），本地不提供「审核通过」「标记通过」。
  - 域名：域名通道（名称/优先级/状态/endpoint + 绑定 RAM）→域名列表→解析记录（RR/类型/值/线路/TTL/优先级/状态）；`domains:read/write` 能力门；AliDNS 实时读写。
- 五态：加载 / 空 / 错误 / 权限不足 / 成功（每页 `data-variant` 可切换，独立 `states.html` 汇总）。
- 移动 390 卡片化（`MobileCardList` 语义：`ItemGroup` + `Item variant="outline"`）。
- 危险操作确认（`ConfirmDestructive` 形态：删除 RAM 删除保护提示、删除通道/记录/模板/签名）。

### Open to change（可改）

- 信息架构与页面结构：层级、分组、区块顺序、主操作位置、列顺序、把「字段堆叠」改为「任务导向」。
- 导航归组：三页统一放在「应用」组，顺序 短信服务 → 阿里云 RAM → 域名管理，彼此可互跳；域名管理新增条目（`/domains`，`domains:read` 能力门，`NetworkIcon`）。
- 低频字段与配置的渐进披露：Endpoint/区域/幂等 id 收进 `details` 折叠区或编辑对话框。
- 说明文字删除（删除测试）、toast 文案、状态徽章文案。
- 移动端响应式断点（<1024 卡片化；768–1023 保留边距；1024–1179 域名工作台单列）。

### Weakness（改写前最弱的三点）

1. **三个孤岛**：RAM 页只说「供短信通道绑定」，看不到域名也在用；短信通道只显示 RAM 名称与掩码，不能跳回 RAM；域名通道同样。用户无法建立「RAM=通用凭据池，被多服务共用」的心智模型。
2. **首屏被说明文字与配置字段淹没**：三个 PageHeader 都有 2–3 行介绍功能的长描述（如 RAM 页 76 字长句 + 卡片标题下又一句说明），通道对话框把区域/Endpoint 放在与名称同级、说明文字占位；sm 页把 6 个 tab 平铺但没有频道运营概览（不知该先看什么）。
3. **长表无主次与聚合**：RAM 表平铺 region/endpoint 等已应移除的字段，缺使用情况聚合；短信「通道」是默认第三个 tab，模板默认 tab 却把发送按钮放在 tab 内容里；域名页是裸两栏表格，没有上下文条、没有空态引导、记录类型筛选不直接可见。

### Directions（一个完整方案，按 verified 边界）

- 采用「**分层作业台**」单一方向：RAM = 凭据池（Pool），短信 = 频道运营台（Console），域名 = DNS 控制台。三页共享壳层，但各自以不同的主任务结构组织：
  - RAM 页：左侧「凭据池」表（首屏即见使用情况聚合单元：`短信通道 N`、`域名通道 N` 可点击跳到对应服务），右侧「服务绑定」与「最近凭据测试」聚合卡；新增/编辑对话框按字段分组（凭据更新折叠在「更换 AccessKey」），删除对话框演示删除保护（仍被绑定则按钮禁用并给出原因）。
  - 短信页：顶部「频道切换器」（仅频道名，无角色后缀）与同行快照事实行（启用通道 / 待审核——当前快照计数 = `draft`+`submitted`，**不做统计卡**）；其下 1 张可溯源统计卡「近 7 天发送」（汇总 + 已送达率 + 7 天迷你堆叠柱状图，整卡可点 → 详情对话框：完整 7 天堆叠柱状图 + 按天明细表）→ Tab 面板（模板/通道/签名/记录/用量）。模板/签名 tab 顶部「从阿里云同步」，行内按状态给「提交审核」（draft/rejected）或「同步状态」（submitted/approved/rejected/disabled）。通道以卡片呈现：绑定 RAM 账户（掩码 + 状态 +「查看 RAM 账户」链接）、区域、Endpoint、默认签名、优先级；RAM 已停用时在原位给出Alert。低频表单（Endpoint/区域、幂等 id）进 `details` 或对话框。
  - 域名页：顶部「域名通道上下文条」（通道选择器 + 绑定 RAM 掩码 + 通道状态 + 测试/编辑/新建）→ 两栏工作台：左域名列表（搜索/分页/选中态），右解析记录面板（搜索 + 类型筛选 chips + 表格/移动卡片 + 新建/编辑/删除对话框）。

## 2. 信息架构

```
Hive 控制台（Sidebar：总览 / 接入 / 应用 / 业务 / 账户 / 管理）
└─ 应用
   ├─ 短信服务 /sms            [sms:read]
   │   ├─ 频道切换器（运营短信 / 营销短信，仅频道名）
   │   ├─ 快照事实行（启用通道 / 待审核 = draft+submitted）
   │   ├─ 可溯源统计卡「近 7 天发送」（迷你 7 天柱状图 → 点击展开详情对话框）
   │   └─ Tabs：模板 · 通道 · 签名 · 记录 · 用量
   │        └─ 模板/签名 tab：顶部「从阿里云同步」+ 行内「提交审核」/「同步状态」/「删除」
   │        └─ 通道卡片 → RAM 账户（掩码/状态）→ 跳转 /aliyun-ram#ram-1
   ├─ 阿里云 RAM /aliyun-ram   [admin-only]
   │   ├─ 凭据池表（名称/描述 · AccessKeyId · 状态 · 使用情况 · 最近检测 · 操作）
   │   │     └─ 使用情况单元 → 短信通道 N / 域名通道 N
   │   └─ 侧栏：服务绑定（短信服务 / 域名管理 → 各自页面）+ 最近凭据测试
   └─ 域名管理 /domains        [domains:read]
       ├─ 域名通道上下文条（通道选择 · 绑定 RAM 掩码 · 状态 · 测试/编辑/新建）
       ├─ 域名列表（搜索/分页）
       └─ 解析记录面板（搜索 · 类型 chips · 表格/卡片 · 新建/编辑/删除）
```

### 三页核心流程

1. **新环境开通**：RAM 空态 →「新增账户」（对话框：名称/描述/AccessKeyId/Secret/状态）→ 测试「凭据有效（aliyun-sts，182 ms）」→ 侧栏「服务绑定」进入短信/域名 → 新建通道绑定该账户。
2. **短信频道运营**：进入 `/sms` → 选择频道（能力门由 `sms:read/send/write/admin` 决定，设计稿按 admin 视角展示全部动作）→ 查看统计卡（点击展开 7 天按天明细）→ 模板/签名 tab「从阿里云同步」拉取列表并对账 → 本地草稿/被拒行点「提交审核」（签名在对话框填写资质 ID、签名来源、备注），审核中/已通过/已停用/已拒绝行点「同步状态」→ 「发送短信」（仅已通过模板；模板+号码+变量，幂等 id 折叠在高级）→ 记录 tab 查看详情抽屉（Sheet）与同步状态。
3. **域名解析变更**：`/domains` → 上下文条选择/确认域名通道与绑定 RAM → 左列选择域名 → 右列搜索/类型筛选 → 「新建记录」（RR/类型/值/线路/TTL/优先级按 MX 自动显示）→ 删除记录二次确认 → 空域名显示引导式空态。

## 3. shadcn 官方件映射（实现侧禁手写）

| 设计物区域 | 官方件（shadcn 官方 registry，base-nova） | 说明 / 当前生产件 |
|---|---|---|
| 壳层/侧栏/顶栏 | `Sidebar`, `SidebarInset`, `SidebarProvider`, `Separator`, `Breadcrumb` | 复用 `AppShell` + `AppSidebar`（sidebar-07），设计稿只镜像外观 |
| 页头 | 组合 `h1` + `Badge` + `Button`（或 `PageHeader` 组合件） | 生产 `blocks/page-header.tsx`；描述文字已删除 |
| 可溯源统计卡 | `Card` + `Chart`（Recharts，官方 base-nova chart 件）+ `Dialog` + `Table` | 生产 `blocks/stat-card-chart.tsx`（`ChartStatCard`；无后端 series 不渲染）；数据来自 `GET /api/sms/usage?bucket=day` |
| 频道切换器 / Tabs | `Tabs`（`data-variant="default"`，`TabsList`/`TabsTrigger`） | 频道切换用 `Tabs` 变体；面板内 5 tab 用官方 `Tabs` |
| 表格 | `Table`, `TableHeader`, `TableBody`, `TableRow`, `TableHead`, `TableCell` | 生产 `components/ui/table.tsx` |
| 移动卡片列表 | `ItemGroup`, `Item`（`variant="outline"`）, `ItemContent`, `ItemTitle`, `ItemDescription`, `ItemActions` | 生产 `MobileCardList` + `Item` 族 |
| 状态徽章 | `Badge` + `blocks/status-badge.tsx`（tone → 语义软底） | 状态色只表状态，不用于强调 |
| 按钮 | `Button`（`default`/`outline`/`ghost`/`destructive`，`size="sm"`/`icon-sm`） | 主操作=`default`（灰墨玻璃），非 teal |
| 表单字段 | `Field`, `FieldLabel`, `FieldDescription`, `FieldError`, `Input`, `Textarea`, `Select` | 对话框内用 `form-stack`；折叠区用 `Collapsible` 或原生 `details`（官方 `Collapsible` 亦可） |
| 对话框/抽屉 | `Dialog`（`DialogContent/Header/Footer`）、`Sheet`（消息详情） | 删除确认用 `AlertDialog`/`ConfirmDestructive`（type-to-confirm 形态） |
| 筛选 chips | `ToggleGroup` / `Toggle`（或 `Button variant="outline" aria-pressed`） | 设计稿的 `.chip-toggle` 映射 `ToggleGroup` |
| 空态/错误/权限 | `Empty`（`EmptyMedia/Title/Description/Content`）、`Alert`（destructive）+ `Collapsible`、`CapabilityGate`/`CapabilityDenied` | 生产 `blocks/empty-state`、`error-state`、`lib/capability-gate` |
| 加载 | `Skeleton`, `Spinner` | 加载时按钮 `disabled`（Loading 锁）；表格骨架与内容同形 |
| Toast | `Sonner`（`toast.success/error`） | 成功/错误/幂等重放提示 |
| 图标 | `lucide-react` 单色（`KeyRoundIcon`, `MessageSquareIcon`, `NetworkIcon`, `ShieldIcon`, `ServerIcon`, `RefreshCwIcon`, `PencilIcon`, `Trash2Icon`, `SendIcon`, `PlusIcon`, `LockIcon`, `CircleAlertIcon`, `TriangleAlertIcon`, `ExternalLinkIcon`, `ChevronDownIcon` …） | 设计稿 SVG 为 lucide 1.70 原路径离线注入（仅演示） |
| 下拉选择 | `Select`（`SelectTrigger/Content/Item/Group`） | 通道/RAM 账户/类型/线路 |
| 能力门 | `can("sms:read")` / `can("sms:write")` / `can("sms:admin")` / `can("domains:read")` / `can("domains:write")`；RAM 由路由 `AdminOnly` 兜底 | 禁 `accountType`/`isAdmin` 式身份枚举分支（壳层已有 `useCapabilities`） |

## 4. 五态清单（每页均具备；`states.html` 汇总）

| 状态 | 阿里云 RAM | 短信服务 | 域名管理 |
|---|---|---|---|
| 加载 | 凭据池骨架行（每行 5 列占位）+ 侧栏骨架；「新增账户」disabled 带 Spinner | 统计卡骨架 + 模板面板骨架；「发送短信」disabled | 通道条骨架 + 域名列表/记录面板骨架 |
| 空 | 引导式：`还没有 RAM 账户` + 说明下一步（新增账户 / 前往短信服务） | `还没有短信分组` + 新建分组（仅 canAdminGroups 可见） | `还没有域名通道` + 新建通道 / 管理 RAM 账户；选中无记录域名时另给「这个域名还没有解析记录」空态 |
| 错误 | `RAM 账户列表暂时无法加载` + 原因 + 重试 + 技术详情（E_INTERNAL / 请求 ID 折叠） | `短信分组暂时无法加载` 同结构 | `域名通道暂时无法加载`（E_ALIYUN_PROVIDER）同结构 |
| 权限不足 | `仅管理员可查看 RAM 账户` + 前往短信服务 | `无法查看短信服务`：说明需 `sms:read` 能力 + 前往 RAM | `无法查看域名管理`：说明需「读取域名」能力（`domains:read`）+ 管理 RAM 账户 |
| 成功 | 表行状态 + 使用情况单元 + 测试 toast `凭据有效 / aliyun-sts · 182 ms`；测试中按钮 disabled + Spinner | 快照事实行 + 可溯源统计卡（迷你图 + 详情对话框）+ tab 内容 + 发送/同步/提交 toast（`已提交发送`、`已从阿里云同步`、`已提交审核`、`状态无变化`） | 记录表/卡片 + 新建/编辑/删除 toast（`已保存解析记录 / 生效时间取决于 TTL`） |
| 额外：删除保护/确认 | 删除 RAM 账户对话框：仍被绑定 → 红框原因 + 删除按钮 disabled | 删除通道/模板/签名确认对话框；写操作由 `sms:write` 能力门决定 | 删除记录/通道二次确认；无通道时空态引导 |

## 5. 删除测试审查（界面文案）

规则：每句文案问「删掉它用户还能正常用吗？」能就删。以下为删除的说明文字（设计稿与建议生产同步）：

| 位置 | 删除前（原基线） | 删除后 | 判定 |
|---|---|---|---|
| RAM 页头 | `集中登记阿里云 RAM 账户凭据，供短信通道绑定；AccessKey 加密保存且只回掩码，编辑时留空即保持不变。` | 删除；保留元信息行 `3 个账户 · 启用 2 · 已停用 1 · 已绑定 2` | 说明文字 → 删 |
| RAM 卡片头 | `短信通道绑定已登记的 RAM 账户后即可发送；AccessKey 只写不读，列表只显示掩码。` | 删除；卡片头仅 `凭据池` + `共 3 个` | 说明文字 → 删 |
| RAM 新增对话框 | `AccessKeyId 与 AccessKeySecret 只写入不回显；服务端加密保存并只返回掩码。短信通道按账户绑定后，区域与 Endpoint 随账户走。` | 删除；编辑时「更换 AccessKey」折叠区摘要 `留空保持不变` | 说明文字 + 过时事实（区域/Endpoint 已不在 RAM）→ 删 |
| RAM 表单字段描述 | `服务端加密保存，接口只回掩码，页面与审计不含明文。` 等 3 处 | 删除；placeholder 保留 `LTAI…`/`填写 AccessKeySecret` | 说明文字 → 删 |
| 短信页头 | `按分组（频道）管理上游短信通道、签名与标准模板（{{var}} 方言），通过已审核模板发送并追踪送达状态与用量。` | 删除；保留元信息 `2 个频道 · 运营短信`（按当前频道切换；无角色文案） | 说明文字 → 删 |
| 短信分组卡 | `选择分组查看其通道、签名、模板、成员、发送记录与用量。` | 删除；改为频道切换器（自解释，仅频道名） | 说明文字 → 删 |
| 短信通道面板 | `上游适配器实例（首个为阿里云 Dysmsapi）。通道绑定已登记的阿里云 RAM 账户；密钥只写不读，响应只回掩码。` | 删除；改为通道卡片结构 + RAM 块（名称/掩码/状态/查看 RAM） | 说明文字 → 删 |
| 通道对话框 | `分组 {groupId} 的上游适配器实例（首个为阿里云）。通道绑定已登记的阿里云 RAM 账户；密钥只写不读。` | 删除；对话框标题 `新建上游通道` + 副标题仅目标分组名 `运营短信` | 说明文字 → 删 |
| 通道 RAM 字段描述 | `区域与 Endpoint 随绑定的 RAM 账户走；停用账户不可选。`（已过时） | 删除；`管理 RAM 账户` 链接 + 账户选项自带 `启用/已停用` 与 disabled | 过时 + 说明 → 删 |
| 发送对话框 | `分组「{group.name}」只能使用已审核通过的模板与签名；requestId 用于幂等重放。` | 删除；副标题 `运营短信 · 仅可使用已通过模板`；`幂等请求 id` 字段在「高级」折叠区，label 自解释 | 说明文字 → 删（保留校验与 placeholder） |
| 模板空态 | `模板在 Hive 中按标准方言编写，审核通过并配置上游模板 code 后即可发送。` | 删除；`还没有模板` + 下一步按钮「新建模板」 | 说明文字 → 删（空态重新组织为标题+动作） |
| 模板表单说明 | `标准方言使用 {{变量}}；变量不重复…`（CardDescription） | 删除；改为「新建模板」对话框，字段标签为主机语法 `模板内容` + placeholder 示例 | 说明文字 → 删（若需校验错误在字段级 error 呈现） |
| 用量 | `只做客观计量（条数、分段与结果），不含价格字段。` | 删除；统计数字与图例自证 | 说明文字 → 删 |
| 记录空态 | `通过已审核模板发送后，记录会出现在这里（号码与正文只显示掩码）。` | 删除；`还没有发送记录` + 说明为什么空（1 句：该频道还没有用已通过模板发送过短信） | 保留空态必需的一句状态，删除用法/掩码解释 |
| 记录筛选空态 | — | `没有符合条件的发送记录` + `换一个状态筛选试试。` + `清除筛选`（按钮） | 筛选无结果时给出清除入口（与生产 `sms-page` 一致） |
| 分组成员空态 | `按分组授予不同账号只读/可发送/管理员角色；admin 与 sms:admin 能力持有者直通全部组。` | 已删除（分组角色/成员界面整体移除；权限只走 `sms:read/send/write/admin` 能力） | 功能删除 → 删 |
| 域名页 | 无原基线；本稿遵循同标准：页头无描述、面板无说明段落；空态/错误/权限仅状态与下一步 | `域名管理` + 元信息 `2 个通道 · 5 个域名` | 新设计即过删除测试 |
| 域名记录空态 | — | `这个域名还没有解析记录` + `添加第一条 A 或 CNAME 记录后，解析即可生效。` + 新建记录 | 空态必需（说清下一步），非功能说明 |

保留的文案（删不掉）：字段标签、placeholder、按钮动作（`新建通道`/`测试`/`编辑`/`删除`/`保存修改`/`从阿里云同步`/`提交审核`/`同步状态`/`发送短信`/`创建记录`）、状态徽章（启用/已停用/凭据有效/校验失败/未检测/待提交/审核中/已通过/待审核；`已拒绝`/`已停用` 为同一 Badge 组件的 danger/neutral 映射）、错误人话 + 错误码折叠、能力名（`sms:read`/`sms:write`/`sms:send`/`sms:admin`/`domains:read`）、计量单位（`aliyun-sts · 182 ms`、`TTL`、`优先级`）。

## 5b. 统计展示规范与数据来源（Owner 2026-12-30）

- 规范：`fde2e-frontend-standards/references/stats-cards.md`——统计卡片必须对应后端可溯源历史时序（按桶聚合），卡内嵌只读迷你图，点击展开只读详细图表与明细；无历史时序不做统计卡；当前快照计数不做统计卡。
- 数据来源：`sms_usage_events`（append-only：`group_id`、`message_id`、`outcome`、`segments`、`created_at`）→ `GET /api/sms/usage?bucket=day` 的 `series`（`day` 为 UTC 日 `YYYY-MM-DD`，字段 `total/sent/delivered/failed/deliveryFailed/segments`；每条消息按窗口内最早事件日归入唯一桶、按最新 outcome 归类；空桶省略、升序；各桶求和 == 同窗口 `summary`）。前端按请求窗口（近 7 天 = 今日 UTC 零点往前 6 天）铺 7 格，无数据日为 0 高度（不伪造数据点）。
- 本稿数据（逐日合计恒等于卡片/详情汇总，含分段；脚本已核对）：
  - 运营短信 7 天合计 `46 / 已送达 44 / 失败 2 / 分段 48`：12-24 `4/4/0/4`、12-25 `6/5/1/6`、12-26 `3/3/0/3`、12-27 `3/3/0/3`、12-28 `6/6/0/6`、12-29 `12/11/1/13`、12-30 `12/12/0/13`（字段顺序：发送/已送达/失败/分段；`failed=1+1`，`delivered=44`，`total=46`，`segments=48`）。
  - 营销短信 7 天合计 `12 / 已送达 11 / 失败 1 / 分段 14`：12-24 `0/0/0/0`、12-25 `2/2/0/2`、12-26 `0/0/0/0`、12-27 `1/1/0/1`、12-28 `2/1/1/3`、12-29 `4/4/0/5`、12-30 `3/3/0/3`。
  - 迷你图/详情柱与按天表逐日同值（迷你图 7 根柱按同一 `days` 数组几何生成）。
- 与生产演示数据的关系：字段与统计口径同源（同一 `series` 结构），数值不同——生产截图脚本 `tools/screenshot-sms.mjs` 的 `USAGE` fixture 是 2 条（1 送达 1 失败：12-27 `1/1/0/1`、12-28 `1/0/1/1`）。
- 组件：`ChartStatCard`（`apps/web/src/components/blocks/stat-card-chart.tsx`）＝ `Card` + 官方 `Chart`（Recharts）+ `Dialog` + `Table`；柱为方形（`radius=0`）、直线网格、语义令牌 `--color-success`/`--color-danger`/`--color-brand-600`；无 `series` 返回 `null`。泛化后由 `StatSeriesSpec`（`series` 堆叠键 + `columns` 按天表列）与 `buildStatWindow`（连续 UTC 日窗口）驱动，SMS 用量为默认 spec。
- **全站推广（feat-hive-stats-rollout，Owner 2026-12-30 规则）**：
  - 可溯源统计卡（3 处）：`/sms` 近 7 天发送（`sms_usage_events` → `GET /api/sms/usage?bucket=day`）；`/pay` 近 7 天订单（`pay_orders.created_at` + `payment_status` → `GET /api/pay/stats/orders?bucket=day`，堆叠 已确认/待支付/争议）；`/apps/points` 近 7 天积分流水（`points_ledger.created_at` + `delta_cents` → `GET /api/apps/points/stats?bucket=day`，堆叠 转入/转出）。
  - 当前快照计数改普通事实行/链接行（不做大字 KPI 卡）：`/` 关键指标（隧道/生效隧道/组织成员/API 令牌）；`/pay` 交易应用/交易渠道/待支付订单/终止的通知投递（保留跳转链接）；`/pay/system` 汇总；`/apps/points` 账户数/已绑定/积分总量/累计转入/累计转出/交易数；`/tunnels` 带宽池四项；`/apps/skills?view=inbox` 待发布/待处理反馈/近 7 天缺口（更正原「30 天缺口」文案，实际后端 `AdminMiss(7,20)` 为 7 天窗口）；`/apps/token-api` 启用概览（去大字 KPI，保留有效数/在线/席位事实小字）。

## 5c. 审核归阿里云与能力门（Owner 2026-12-30）

- **审核归阿里云**：模板/签名本地不提供「审核通过」「标记通过」；服务端状态集合为 `draft`（待提交）/`submitted`（审核中）/`approved`（已通过）/`rejected`（已拒绝）/`disabled`（已停用），设计稿样例行展示「待提交 / 审核中 / 已通过」三种主状态（同一 `Badge` 组件 + 语义色映射；`rejected= danger`、`disabled= neutral`，与生产状态映射一致），审核结果只来自阿里云同步。
- **列表来自阿里云**：模板 tab / 签名 tab 顶部「从阿里云同步」（`data-sync-remote="templates|signatures"`）对应 `POST /api/sms/groups/{groupId}/templates/sync-remote`、`/signatures/sync-remote`；按 TemplateCode / SignName 对账（已登记更新状态，未登记自动导入，本地草稿保留，本地多出的不自动删除）。
- **行内操作**：`draft`/`rejected` → 「提交审核」（模板直接提交；签名弹提交表单：资质 ID、签名来源 0–5、备注可选）；其余状态（`submitted`/`approved`/`rejected`/`disabled`）→ 「同步状态」（单条 `POST .../sync`，设计稿演示为 toast）；保留「删除」。设计稿样例行展示 `draft`（提交审核）与 `approved`/`submitted`（同步状态）两类操作。
- **无分组角色**：删除「成员」tab、成员面板/添加成员对话框、页头/频道切换器「我的角色」文案；访问与动作只按能力 `sms:read`（查看）/`sms:send`（发送、消息状态同步）/`sms:write`（配置、提交阿里云审核、从阿里云同步）/`sms:admin`（分组、通道、RAM 账户选项）。设计稿按 admin 视角展示全部频道与写操作（两频道均为可写/可发送）。
- **快照事实**：频道切换器旁「待审核」= `draft` + `submitted`（模板与签名同口径；设计稿 运营短信 3 = 模板 1 + 签名 2；营销短信 1 = 模板 1）。保留文案「待审核」（spec 与生产同口径）。

## 6. 验证与已知不足

- **设计 lint**：`design-lint.mjs` 对四个 HTML × `design-system.md` 均 `0 violation(s), 0 warning(s)`（65 个 token 色、2 个字体族；颜色全部来自 `design-system.md`）。`--spacing` 模式有少量非刻度像素（`1px` 边框/`-1px` 定位、`5px`/`9px` 等控件微距、`18px` 面板内距），属控件尺寸与几何微调，未逐项纳入 spacing token（设计系统的 spacing 表按 Tailwind 半档给出，圆角/控件高度不在其中）。
- **design audit（`audit.mjs --surface operate`）**：四页在 1440/1024/768/390 均 `must-fix 0`；仅剩 advisory：`domains` 在 1440/1024 的 `tableNumbers`（值列 `47.98.120.66` 被数值正则误判为数值列）与 `states` 在 390 的 `noSectionNav`（长页无锚点），均为可解释的误报/可接受项。
- **截图**：`screenshots/` 共 49 张：每页 1440 + 390 的 success 与 loading/empty/error/forbidden，`states__1440/390`，另有对话框/Sheet/频道 tab/签名 tab/用量/统计详情对话框（`sms-dialog-stats-detail__1440.png`）/记录筛选空态（`sms-messages-filtered-empty__1440.png`）/签名提交对话框（`sms-dialog-sign-submit__1440.png`）/域名无记录态截图。本 change 新增 4 张：`sms-templates__1440.png`、`sms-signatures__1440.png`、`sms-signatures__390.png`、`sms-dialog-sign-submit__1440.png`（并重拍 18 张受影响的 sms/states 截图）。已用原生 vision 读图检查：无横向溢出、无裁切；对比度实算全部 ≥4.5:1（正文/弱化/语义色/占位符）；无说明文字、无 emoji、无外部资源（standalone file:// 可开）。
- **交互**：用真实 pointer 操作验证了 RAM 新增/编辑/删除保护/测试、短信频道切换/能力视角/发送校验/从阿里云同步 toast/提交审核（模板直提、签名表单校验）/同步状态/消息详情 Sheet、域名选择/搜索/类型筛选/无结果空态/新建校验/删除确认，均无 console error。
- **已知不足**：
  1. 设计稿为静态演示数据（命名类演示数据与 production screenshot scripts 一致：`短信主账号`/`运营短信`/`hive.example.cn`；统计卡数值不同，见 §5b），不是真实后端返回；`使用情况` 中 `域名通道 N` 依赖新 `usedBy` 契约实现。
  2. 频道切换器在移动端横向滚动；若生产频道多于 2 个需换 `TabsList` 可滚动或下拉。
  3. 短信统计卡「近 7 天发送 / 已送达率」由 `GET /api/sms/usage?bucket=day&from=<7 天 UTC 窗口>` 的 `series` 驱动（`sms_usage_events` 按 UTC 日分桶：每条消息按窗口内最早事件日归桶、按最新 outcome 归类，各桶求和恒等于 `summary`；空桶省略，前端按 7 日 UTC 窗口补 0 高度坐标）。后端无 `series` 时前端**不渲染统计卡**（规范 `fde2e-frontend-standards/references/stats-cards.md`：无历史时序不做统计卡）。「启用通道」「待审核」是当前快照计数，只作频道切换器旁的普通事实行，不做卡片。
  4. 域名记录表在 1024 宽度下需横向滚动承载 8 列（设计稿用 1024 断点单列工作台 + 表格内部横滚）；生产实现沿用 `Table` 的 `overflow-x-auto`。
  5. RAM 页的「服务绑定」「最近凭据测试」聚合卡由现有 `usedBy`/`lastCheckedAt` 可推导，无新增接口。
  6. 未提供亮色变体（solid-glass 暗色是设计原态；亮色由令牌自动翻面，不在本设计稿范围）。

## 7. 文件清单

```
design/hive-cloud/
├─ README.md              本文件（边界 / IA / 流程 / 映射 / 五态 / 删除测试 / 统计规范 / 检查）
├─ design-system.md        hive-cloud 设计系统（Colors/Fonts/Spacing/Radii/Usage；design-lint 读取）
├─ brief.md                设计 brief（OpenDesign 口径：产品框架、目标、约束）
├─ aliyun-ram.html         /aliyun-ram 设计稿（1440 + 390；五态切换 + 对话框）
├─ sms.html                /sms 设计稿（频道切换 + 5 tab + 发送/同步/提交审核/记录 Sheet）
├─ domains.html            /domains 设计稿（通道上下文条 + 域名列表 + 解析记录 CRUD）
├─ states.html             五态汇总（3 列 × 5 态）
└─ screenshots/            49 张 PNG（1440/390 各态 + 对话框 + tab 态（`sms-templates__1440`、`sms-signatures__1440/390`）+ 统计详情对话框 + 签名提交对话框 `sms-dialog-sign-submit__1440` + 筛选空态 + 五态汇总）
```
