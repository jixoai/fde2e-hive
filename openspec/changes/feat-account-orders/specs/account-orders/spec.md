# account-orders Specification (delta: feat-account-orders)

## Purpose

accounts 用户端「订单」：以当前登录用户为主体，展示其支付订单（充值/商品订单），支持取消支付中订单与重新打开支付中订单的收银台完成扫码支付；与 hive 管理端「交易」区分——交易是订单 + 支付管理（支付渠道 + 商品管理）的控制面，用户端订单只属于当前用户。

## ADDED Requirements

### Requirement: 用户订单页与导航

accounts 用户端 MUST 提供一级导航「订单」（`/orders`，扁平一级导航内，位于「我的应用」之后或相邻；所有人类账号可见）；页面 MUST 只列当前登录用户自己的订单（按创建时间倒序、分页/加载更多），MUST NOT 出现其他用户订单或管理端「交易」控制台导航。每张订单/行 MUST 展示商品名、订单状态（待支付/排队中/已支付/已取消/已过期的中文标签）、金额（原价与实付/应付，含尾数「幸运红包 −¥0.01」/「手续费 +¥0.01」文案）、创建时间、收银台操作。空态 MUST 给出引导（如「还没有订单」+ 去「我的应用」/「首页」）；加载/错误/成功态齐备。

#### Scenario: 订单列表只属于当前用户

- **WHEN** 用户打开账户用户端「订单」页
- **THEN** 列出其本人（账号归属唯一真源）订单；他人订单不出现；侧栏「订单」条目激活；页面为消费级白话（不出现 pay:read 能力 slug、不出现「交易」控制台入口）

#### Scenario: 空态与五态

- **WHEN** 当前用户没有任何订单，或接口失败
- **THEN** 空态显示引导与入口；失败态显示人话原因与重试按钮

### Requirement: 支付中订单动作（取消与打开收银台）

用户在「订单」页 MUST 能：对支付中（queued/pending）订单执行「取消订单」（经确认对话框；queued 直接取消，pending 关闭 PAY 订单并立即释放锁定金额；成功后列表与状态即时刷新并提示）；对 pending 订单执行「打开收银台 / 继续支付」（跳转或打开 `checkoutUrl` 收银台完成扫码支付；`checkoutUrl` 由服务端从密文 checkout token 生成，列表/详情 DTO 中下发）。已支付（credited/CONFIRMED）、已取消/已过期订单 MUST NOT 显示取消/继续支付动作；对已支付订单点取消 MUST 返回 409 `E_CONFLICT`（服务端兜底）。操作失败 MUST 给出可读错误（含 409/404/403 文案），权限不足/未登录给出可读态。

#### Scenario: 取消支付中订单

- **WHEN** 用户在「订单」页对一张 pending 订单点「取消订单」并在确认对话框确认
- **THEN** 调用用户端取消端点；订单状态变为「已取消」；锁定金额立即释放并可被队列重分配；页面显示成功回执（Toast/行内）；按钮消失

#### Scenario: 打开收银台完成扫码支付

- **WHEN** 用户对一张 pending 订单点「继续支付」/「打开收银台」
- **THEN** 打开 `checkoutUrl`（`https://pay.fde2e.com/checkout/<token>`）收银台页并展示二维码；用户扫码付款后返回订单页状态变为「已支付」（SSE/轮询刷新，勿要求手动重启/刷新）

#### Scenario: 已支付订单不可取消

- **WHEN** 用户对已支付订单调用取消端点
- **THEN** 服务端返回 409 `E_CONFLICT` 且不改订单；前端不显示取消按钮

### Requirement: 用户订单后端接口

服务端 MUST 提供 accounts 会话可用的用户订单接口：`GET /api/me/orders?limit=&offset=`（仅返回当前账号订单、按创建时间倒序；含商品、状态、金额、时间、`checkoutUrl`（pending 时）、`canCancel`/`canPay` 等投影字段；仅 `accounts` 受众 + 人类账号可调用，机器凭据 403/401 规则同 `/api/me/*`）；`POST /api/me/orders/{id}/cancel`（仅本人订单；queued → cancelled；pending → 关闭 PAY 订单并释放锁定金额，再按队列分配；非支付中返回 409 `E_CONFLICT`；未知/他人订单 404 `E_NOT_FOUND` 不泄露存在性；写审计 `me.order.cancelled`（或复用既有 chat.recharge.order.cancelled 口径需评审确认））。接口 MUST 与「交易」管理面 `/api/pay/*` 分离，用户端只暴露本人订单的读与取消（不含改价、对账、密钥、渠道、商品管理）。

#### Scenario: 用户端只读本人订单与取消

- **WHEN** 登录用户 `GET /api/me/orders` 或 `POST /api/me/orders/{id}/cancel`
- **THEN** 只命中本人订单（账号由会话绑定，拒绝客户端指定 accountId）；他人/不存在订单统一 404；pending 订单取消后 PAY 订单 CLOSED 且金额释放；未登录 401，机器凭据 403

#### Scenario: 用户订单来源

- **WHEN** 服务端读取用户订单
- **THEN** 订单归属以 `chat_recharge_orders.account_id`（及后续商品/充值订单模型的用户归属）为唯一真源；订单由 Chat/商品充值下单入口创建，可经用户订单列表查询、取消并重新打开收银台；不含已废弃的 P2P 订单表（零存储）
