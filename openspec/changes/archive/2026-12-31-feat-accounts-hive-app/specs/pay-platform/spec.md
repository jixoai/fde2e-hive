# pay-platform Specification (delta: feat-accounts-hive-app)

## MODIFIED Requirements

### Requirement: 能力目录与 /me 派生

迁移 SHALL 注册 `pay` 能力组与 `pay:read/operate/secrets/reconcile/admin` 定义（`pay:secrets`、
`pay:admin` risk=danger），并在 `/me` 返回派生能力（admin⇒operate⇒read；被分配应用的账号可获得
应用级能力摘要 `pay.app:<appid>:read|operate|manage`，仅作 UI 摘要，不作为令牌 scope）；机器令牌 scope
白名单 MUST 包含全局五项 `pay:read/operate/secrets/reconcile/admin`。

#### Scenario: 导航与接口一致

- **WHEN** 非 admin 账号被授予 `pay:operate` 或 `pay:admin`
- **THEN** `/me` 同时包含 `pay:read` 且 API 放行，hive 管理端「应用」组保留「交易」条目（能力门 `pay:read` / `pay.app:*`，admin 直通）；未被授权时 hive 导航隐藏且 API 返回 403
- **WHEN** 账号查看 `account.fde2e.com` 用户端导航或访问 `/pay`
- **THEN** 用户端扁平导航不显示「交易」top-level 条目，且 accounts 域已删除 `/pay` 控制台路由（Alpha 零兼容，旧链接落 NotFound）；internal 账号经「Hive」应用进入 hive 管理端 `/pay`（能力门不变）；external 账号不进入 hive 管理端，其用户订单入口为 accounts 用户端「订单」页（`/orders`，另见 feat-account-orders，该 change 未合入前 external 的 `pay` 应用卡在 accounts UI 不渲染、无死链），交易控制面仅在 hive 管理端承载

#### Scenario: 应用内写动作按应用角色（分配角色与全局能力等价）

- **WHEN** 非 admin 账号被分配某应用 manage/operate 角色（无全局 `pay:operate`）
- **THEN** 该账号可在该应用执行对应角色的写操作（编辑配置、绑定渠道、分配账号、关单、重试通知），
  前端以 `myRole`（或 `pay:admin`）判定；全局 `pay:operate` 不替代应用 read 角色（非 owner 无更高
  分配时应用内写操作仍 403）；**写路由的全局能力门对浏览器会话同样生效**：仅持 `pay:read` 或
  `pay:secrets` 的 owner 访问写路由（`PUT/DELETE /api/pay/apps/{id}`、绑定/分配 PUT、关单、通知重试等）
  返回 403（owner 只读时 `myRole` 投影为 `read`）；`pay:secrets`/`pay:reconcile` 仍额外要求全局显式授予；
  被分配 manage 的账号调用 `PUT /api/pay/apps/{id}`、渠道绑定/分配替换与 `DELETE` 返回 200 而非 403；
  被分配 operate+ 的账号可只读归属者渠道详情（渠道变更仍需归属账号且全局 `pay:operate`）

### Requirement: 交易模块子导航与入口

Hive 控制台交易模块（`/pay/*`，仅 hive 管理端承载；accounts 域已删除 `/pay` 双入口路由）SHALL 在模块容器内
提供常驻子导航（shadcn `Tabs` `variant="line"` 行内页签 + `NavLink` 深链），覆盖总览 `/pay`、应用
`/pay/apps`、渠道 `/pay/channels`、订单 `/pay/orders`、对账中心 `/pay/reconciliation`、通知投递
`/pay/notifications`、交易系统 `/pay/system` 七个页签。

#### Scenario: 从总览到渠道页

- **WHEN** 持有 `pay:read` 的账号在 `/pay` 总览点击「交易渠道」指标卡或子导航「渠道」
- **THEN** 跳转到 `/pay/channels` 渠道列表，子导航「渠道」为激活态

#### Scenario: 详情页激活所属页签

- **WHEN** 访问 `/pay/channels/{id}` 或 `/pay/orders/{id}`
- **THEN** 子导航对应「渠道」/「订单」页签为激活态，其余页签可继续跳转

#### Scenario: 子导航在双入口可用

- **WHEN** 在 hive 管理端（`hive.fde2e.com/pay`）打开交易模块；或在 accounts 域请求 `/pay`（旧双入口链接）
- **THEN** hive 管理端渲染完整子导航且链接为入口内相对路径，不产生跨域死链；accounts 域因已删除 `/pay` 路由（Alpha 零兼容）落 NotFound，不再提供 accounts 入口的子导航（本 delta 与 feat-account-orders 的 pay-platform delta 归档合并时需人工对齐本段）
