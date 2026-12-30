# tunnel-ui Specification (delta: fix-hive-login-entry)

## MODIFIED Requirements

### Requirement: 入口与可发现性

Hive 管理端「应用」组 SHALL 有「隧道」导航项（`/tunnels`，`tunnels:read`，admin 直通）；accounts 用户端导航 MUST NOT 出现该条目，可达性经「我的应用」卡片等入口；面包屑/页面标题 SHALL 正确显示当前页；不得要求用户记忆 URL。

#### Scenario: 从账户中心进入

- **WHEN** 用户在 accounts 展开导航并查看「通道管理」入口，或经「我的应用」卡片进入隧道
- **THEN** accounts 用户端导航不显示「隧道/通道管理」条目；经卡片或直达 `/tunnels` 仍进入通道管理页且面包屑/页面标题正确
- **WHEN** admin 在 hive 管理端「应用」组点击「隧道」
- **THEN** 进入 `/tunnels` 通道管理页且导航高亮/面包屑正确
