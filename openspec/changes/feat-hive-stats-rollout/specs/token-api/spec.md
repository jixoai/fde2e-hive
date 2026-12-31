# token-api Specification (delta: feat-hive-stats-rollout)

## ADDED Requirements

### Requirement: Token API 启用概览为入口与快照事实

`/apps/token-api` 顶部「启用概览」MUST 以双入口（企业成员账号 / 访客授权码）呈现：标题 + 说明 +
动作链接，点击进入对应 Tab；有效数/在线设备/席位等当前快照 MUST 以普通事实小字呈现，MUST NOT 做
大字 KPI 数字卡；单侧接口失败时显示不可用且不编造数字，双侧失败整体隐藏。

#### Scenario: 入口切换 Tab
- GIVEN 成员与授权码列表都返回数据
- WHEN 打开 `/apps/token-api` 并点击「管理授权码」
- THEN 切换到访客授权码 Tab；概览不再出现大字 KPI 数字，仅事实小字（有效数/在线/席位）

#### Scenario: 单侧失败不编造数字
- GIVEN 成员列表失败、授权码成功
- WHEN 渲染启用概览
- THEN 成员侧显示「暂时无法加载」，授权码侧仍可进入并显示事实小字
