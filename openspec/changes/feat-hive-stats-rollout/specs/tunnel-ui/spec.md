# tunnel-ui Specification (delta: feat-hive-stats-rollout)

## MODIFIED Requirements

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
