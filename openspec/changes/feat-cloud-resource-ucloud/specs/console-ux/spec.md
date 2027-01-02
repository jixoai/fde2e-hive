# console-ux Specification (delta: feat-cloud-resource-ucloud)

## ADDED Requirements

### Requirement: 云资源控制台页（/cloud）

控制台 `/cloud` SHALL 按 `design/hive-cloud` 设计物呈现「云资源」作业台，作为前端 lane 的交付口径：
页面通过 `can("cloud:read")` 能力门（admin 直通；缺能力显示权限不足态且不请求接口），顶部展示 provider
与扫描范围（`scannedRegions`）、手动刷新动作（触发 `refresh=1`）、跨地域错误汇总（`errors[]` 以稳定码
+ 可读文案呈现，不出现上游原文）。主区为实例表，行内动作以 `can("cloud:operate")` 为能力门。
页面 MUST 使用 shadcn 官方件与 solid-glass 令牌、MUST 覆盖加载/空/错误/权限不足/成功五态、MUST 移动端卡片化。

#### Scenario: 未配置显示配置指引

- GIVEN `GET /api/cloud/providers` 返回 `configured:false`
- WHEN 管理员打开 `/cloud`
- THEN 页面展示配置指引（指出服务端环境变量 `UCLOUD_ACCESS_KEY_ID`/`UCLOUD_ACCESS_KEY_SECRET`），
  不请求 `/api/cloud/instances`，无 500/死链

#### Scenario: 部分地域失败可见

- GIVEN `GET /api/cloud/instances` 返回非空 `errors[]`
- WHEN 渲染页面
- THEN 已成功地域的实例正常展示，顶部错误汇总列出失败地域与稳定码对应的人话（不出现上游原文），不阻塞表格与动作

#### Scenario: 缺能力权限不足态

- GIVEN 非 admin internal 账号缺少 `cloud:read`
- WHEN 直接访问 `/cloud`
- THEN 页面显示缺 `cloud:read` 的权限不足态且不请求云资源接口

### Requirement: 云资源实例表与生命周期确认对话框

实例表 SHALL 展示名称/ID、类型标签（`轻量云主机` / `云主机`）、地域/可用区、状态徽标（`running`/`stopped`/
`starting`/`stopping`/`unknown` 五态映射）、规格（vCPU/内存/磁盘/磁盘类型）与 IP（私网/公网，空值显示「—」）。
生命周期动作 MUST 先弹出确认对话框（文案点明实例名称/地域/动作影响；`stop` 与 `reboot` 为高风险提示），
确认后以 `confirm:true` 提交；成功 toast + 刷新列表，失败展示可读错误（含 502 固定文案与 503 配置指引），
MUST NOT 展示上游 `Message`。

#### Scenario: 动作需确认

- GIVEN 管理员对一台 Running 的轻量云主机点击「停止」
- WHEN 打开确认对话框并确认
- THEN 请求体 `confirm:true` 且 `action:"stop"`；成功后列表刷新；取消对话框不发请求

#### Scenario: 动作失败可读错误

- GIVEN 动作端点返回 502 `E_CLOUD_PROVIDER`
- WHEN 确认对话框提交后失败
- THEN 页面展示固定可读错误与重试入口，不展示上游原文或密钥；列表保持原状态
