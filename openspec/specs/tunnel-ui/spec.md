# tunnel-ui Specification

## Purpose
TBD - created by archiving change tunnel-worker-service. Update Purpose after archive.

## Requirements

### Requirement: 通道管理页

Hive Web SHALL 提供登录后可访问的「通道管理」页：普通账号只看/管理自己的通道，admin
可查看全库并按状态/所有者筛选；列表 MUST 展示域名、服务、目标、状态、创建/过期时间与
操作；MUST 覆盖加载、空、错误、正常四态，并在 390/1280 宽度与亮暗主题下可用。
带宽池（总额度/固定预留/弹性池/TURN 预留）是当前快照读数，MUST 以普通事实行呈现（含池条与
「调整 TURN 预留」入口），MUST NOT 做成大字 KPI 卡片。

#### Scenario: 普通账号列表

- **WHEN** 普通账号打开通道管理页
- **THEN** 只看到自己的通道，无全库视图入口

#### Scenario: 空态与错误态

- **WHEN** 无通道或接口失败
- **THEN** 分别显示引导空态或可重试错误提示，不出现无限骨架

#### Scenario: 带宽池为普通事实行

- **WHEN** 打开 `/tunnels` 且带宽接口返回额度、固定预留、弹性池、TURN 预留
- **THEN** 四项以普通事实行展示（数值与 `GET /api/tunnels/bandwidth` 一致），不渲染大字统计卡；池条与「调整 TURN 预留」按钮仍可用

### Requirement: 创建向导与一次性配置

隧道创建 Sheet SHALL 以 3 步 `Steps` 步骤工作流组织「选择模式 → 填写目标 → 命名与额度」，
MUST NOT 手写「第 N 步 / 共 M 步」文案或 `Progress` 进度条替代步骤条；步骤条 MUST 呈现
`ol`/`li` 语义、当前步 `aria-current="step"` 与 `data-status`，已完成步 SHALL 可回跳修改且不丢草稿。
创建向导 SHALL 保留既有校验与提交：`wizardStepIssues` 逐步拦截并在当前步就地列出问题，
有阻塞项时 MUST NOT 前进或提交；配额耗尽时固定模式创建按钮 MUST 禁用并就地说明；
提交 payload MUST 与 `buildCreateInput` 一致；创建成功后 MUST 展示可复制的 frpc TOML 与令牌回显路径，
不得在列表或后续页面回显令牌。

#### Scenario: 创建成功展示配置

- **WHEN** 用户提交合法的创建表单
- **THEN** 展示完整 frpc 配置与复制按钮，关闭后列表只显示脱敏通道信息

#### Scenario: 配额超限

- **WHEN** 创建触发配额上限
- **THEN** 对话框展示配额错误与上限值，不关闭表单，不产生通道

#### Scenario: 三步前进与回退

- **WHEN** 用户打开创建隧道 Sheet，依次点「下一步」通过模式、目标进入命名与额度步
- **THEN** 步骤条当前步随步骤切换且 `aria-current="step"` 只落在当前步；已完成步可通过步骤条或「上一步」返回且已填内容保留

#### Scenario: 校验拦截不前进

- **WHEN** 在填写目标步未填上游地址点「下一步」，或在命名与额度步 label 为空点「创建隧道」
- **THEN** 不切换/不提交，当前步就地显示「还有 N 项需要处理」与逐条问题

#### Scenario: 额度耗尽禁用创建

- **WHEN** 服务端返回的剩余可固定预留低于单隧道下限且用户使用固定带宽模式
- **THEN** 命名与额度步显示「固定带宽已无余量」并关联说明，创建按钮禁用

#### Scenario: 窄屏步骤条与触控

- **WHEN** 390 宽度打开创建隧道 Sheet
- **THEN** 页面与 Sheet 均无横向溢出，步骤条纵向排列，步骤触发器与页脚按钮高度 ≥44px

### Requirement: 吊销

吊销 MUST 经确认对话框执行，说明「路由立即 404、请停止本机 frpc」；成功后列表状态变为
revoked/expired；失败 MUST 显示可重试错误且不乐观改状态。

#### Scenario: 吊销确认

- **WHEN** 用户确认吊销一条 active 通道
- **THEN** 列表状态更新为已吊销，域名随即不可访问

### Requirement: 入口与可发现性

Hive 管理端「应用」组 SHALL 有「隧道」导航项（`/tunnels`，`tunnels:read`，admin 直通）；accounts 用户端导航 MUST NOT 出现该条目，可达性经「我的应用」卡片等入口；面包屑/页面标题 SHALL 正确显示当前页；不得要求用户记忆 URL。

#### Scenario: 从账户中心进入

- **WHEN** 用户在 accounts 展开导航并查看「通道管理」入口，或经「我的应用」卡片进入隧道
- **THEN** accounts 用户端导航不显示「隧道/通道管理」条目；经卡片或直达 `/tunnels` 仍进入通道管理页且面包屑/页面标题正确
- **WHEN** admin 在 hive 管理端「应用」组点击「隧道」
- **THEN** 进入 `/tunnels` 通道管理页且导航高亮/面包屑正确

### Requirement: 视觉与响应式基线

页面 MUST 只组合 shadcn 官方底座件（Card/Table/Dialog/AlertDialog/Field/Select/Input/
Empty/Skeleton/Badge/Button 等），使用语义色令牌与 lucide 单色图标；390 宽度下表格
MUST 可横向滚动且操作列 sticky；亮暗主题 MUST 均可读。

#### Scenario: 移动端可用

- **WHEN** 390px 视口打开通道管理页
- **THEN** 无横向溢出页面级滚动，操作按钮可见，文本不重叠

#### Scenario: 暗色可读

- **WHEN** 暗色主题打开任一新状态
- **THEN** 文本/边框/状态 Badge 对比度正常，无硬编码亮色底
