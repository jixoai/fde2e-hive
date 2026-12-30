# console-ux Specification (delta: feat-hive-cloud-domains-ui)

## ADDED Requirements

### Requirement: 域名管理 DNS 控制台

控制台 `/domains` SHALL 按 `design/hive-cloud` 设计物重组为 DNS 控制台：顶部通道上下文条选择域名通道
（绑定 RAM 掩码/状态/测试/编辑/新建），主区为双栏工作台（左域名列表带搜索/分页/选中；右解析记录
带搜索、类型筛选、新建/编辑/删除与无记录空态）。页面 MUST 使用 shadcn 官方件与 solid-glass 令牌，
MUST 删除功能说明长文案，MUST 覆盖五态与移动端卡片化，MUST 通过 `can("domains:read")` 能力门。

#### Scenario: 域名记录长值不溢出
- GIVEN 某域名存在超过 60 字符的 TXT/记录值
- WHEN 在 1440 宽度查看解析记录表
- THEN 记录值列在限定宽度内换行/截断，不覆盖线路/TTL/优先级/状态/操作列，页面无横向溢出。

#### Scenario: TTL 输入约束
- GIVEN 打开新建/编辑解析记录对话框
- WHEN 输入 TTL 小于 600 或大于 86400
- THEN 字段级校验阻止提交并提示 600–86400，不发起请求。

#### Scenario: 域名页通道回链
- GIVEN 域名通道绑定某 RAM 账户且当前为 admin
- WHEN 在 hive 入口点击上下文条的「管理 RAM 账户」
- THEN 导航到 `/aliyun-ram`；非 admin 不显示该链接。
- WHEN 在 accounts 入口（路由表无 `/aliyun-ram`）查看同一链接
- THEN 链接指向 hive 域的 `/aliyun-ram`，不出现内部死链。

#### Scenario: 编辑历史低 TTL 记录
- GIVEN 某解析记录历史 TTL 低于 600（如 300）
- WHEN 在编辑对话框未改动 TTL 保存
- THEN 提交体不包含 `ttl`（服务端保持原值），不因 600–86400 校验锁死；
- WHEN 显式把 TTL 改为 599 或 86401
- THEN 字段级校验阻止提交，不发起请求。

#### Scenario: 停用通道刷新与页头元信息
- GIVEN 当前仅选中一个已停用通道
- WHEN 点击页头「刷新」
- THEN 仅刷新通道，不请求 `/api/domains`；页头只显示「N 个通道」而非「N 个通道 · 0 个域名」。

#### Scenario: 切换通道不串用旧域名
- GIVEN 工作台已加载通道 A 的域名与记录
- WHEN 切换到通道 B
- THEN 不会以旧域名 + 通道 B 的 channelId 发起解析记录请求。
