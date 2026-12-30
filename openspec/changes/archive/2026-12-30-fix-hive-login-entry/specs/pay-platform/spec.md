# pay-platform Specification (delta: fix-hive-login-entry)

## MODIFIED Requirements

### Requirement: 能力目录与 /me 派生

迁移 SHALL 注册 `pay` 能力组与 `pay:read/operate/secrets/reconcile/admin` 定义（`pay:secrets`、
`pay:admin` risk=danger），并在 `/me` 返回派生能力（admin⇒operate⇒read；被分配应用的账号可获得
应用级能力摘要 `pay.app:<appid>:read|operate|manage`，仅作 UI 摘要，不作为令牌 scope）；机器令牌 scope
白名单 MUST 包含全局五项 `pay:read/operate/secrets/reconcile/admin`。

#### Scenario: 导航与接口一致

- **WHEN** 非 admin 账号被授予 `pay:operate` 或 `pay:admin`
- **THEN** `/me` 同时包含 `pay:read` 且 API 放行，hive 管理端「应用」组保留「交易」条目（能力门 `pay:read` / `pay.app:*`，admin 直通）；未被授权时 hive 导航隐藏且 API 返回 403
- **WHEN** 账号查看 `account.fde2e.com` 用户端导航
- **THEN** 用户端扁平导航不再显示「交易」top-level 条目；具 `pay:read` / `pay.app:*` 或被分配应用角色的账号仍可经「我的应用」卡片或直达 `/pay`（双入口路由）进入交易模块

#### Scenario: 应用内写动作按应用角色（分配角色与全局能力等价）

- **WHEN** 非 admin 账号被分配某应用 manage/operate 角色（无全局 `pay:operate`）
- **THEN** 该账号可在该应用执行对应角色的写操作（编辑配置、绑定渠道、分配账号、关单、重试通知），
  前端以 `myRole`（或 `pay:admin`）判定；全局 `pay:operate` 不替代应用 read 角色（非 owner 无更高
  分配时应用内写操作仍 403）；**写路由的全局能力门对浏览器会话同样生效**：仅持 `pay:read` 或
  `pay:secrets` 的 owner 访问写路由（`PUT/DELETE /api/pay/apps/{id}`、绑定/分配 PUT、关单、通知重试等）
  返回 403（owner 只读时 `myRole` 投影为 `read`）；`pay:secrets`/`pay:reconcile` 仍额外要求全局显式授予；
  被分配 manage 的账号调用 `PUT /api/pay/apps/{id}`、渠道绑定/分配替换与 `DELETE` 返回 200 而非 403；
  被分配 operate+ 的账号可只读归属者渠道详情（渠道变更仍需归属账号且全局 `pay:operate`）
