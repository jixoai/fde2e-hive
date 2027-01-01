# points-admin — delta

## ADDED Requirements

### Requirement: 积分管理按余额展示

`/apps/points` 账户积分与流水页 MUST 展示余额（`balance_cents`，可花费）与流水后的余额（`balance_after_cents`），
说明文案 MUST NOT 出现「上限 / cap / Magpie total cost」；`/apps/points/stats` 的 `totalPointsCents` 为全部绑定余额之和。
`/api/apps/magpie/bindings` 与 accounts 选项 MUST 只返回余额（`balanceCents`，语义=余额）、`usedCents`、`usageSyncedAt`
与分组/并发/掩码，不再返回 `remainingCents`；`defaultBalanceCents` 语义为「新绑定用户的初始余额」，只在首次绑定（`/api/chat/key/ensure`）时使用；
调整绑定只改分组（未提供 `balanceCents`）时必须保留现有余额。

#### Scenario: 绑定列表只显示余额与已用
- GIVEN 用户余额 967、已用 33
- WHEN 管理员查询 `/api/apps/magpie/bindings`
- THEN 项含 `balanceCents=967`、`usedCents=33`、无 `remainingCents`；`/apps/magpie` 表头为「余额 / 已用 / 并发」，不再有「余额上限 / 上限」列

#### Scenario: 积分账户列表展示余额
- GIVEN 用户绑定余额 967
- WHEN 管理员查看 `/apps/points` 账户积分
- THEN 显示 967 积分（余额），页面说明不提「上限」
