# magpie-service Specification

## Purpose
Hive 对 Magpie 网关实例、用户分组、登录者专属 gateway key 与余额额度（Magpie total cost 上限）的管理能力，
为 chat 等应用提供“登录者本人专属 Key”的统一凭据与配额底座。

## Requirements

### Requirement: Magpie 服务实例管理

Hive SHALL 提供仅管理员可调用的 `/api/apps/magpie/services` 管理接口：列表响应 MUST 只含
`webKeyConfigured` 与掩码，MUST NOT 返回 Web Key 明文；新增/修改 MUST 以 AES-256-GCM 加密保存
Web Key（AAD 绑定服务 id），审计 MUST NOT 含明文；地址 MUST 为 https（本机回环允许 http）。
首个服务 MUST 自动成为默认；已有绑定的服务 MUST NOT 改 baseUrl 或删除；被 Chat 应用配置绑定的
服务 MUST NOT 停用或删除（409）；停用服务 MUST 允许清空 Web Key（空 bytea，满足 NOT NULL）。

#### Scenario: 保存与掩码回显
- GIVEN 管理员新增 `fde2e` 实例（baseUrl + Magpie Web Key）
- WHEN 调用 `GET /api/apps/magpie/services`
- THEN 返回 `webKeyConfigured:true` 与 `webKeyMask:"••••••••"`，响应与审计均不含 Web Key 明文。

#### Scenario: 连通性测试
- GIVEN 已配置 Web Key 的 Magpie 实例
- WHEN 管理员调用 `POST /api/apps/magpie/services/{id}/test`
- THEN 服务端使用保存的 Web Key 登录并列出网关 Key，返回 `keyCount` 与延迟。

#### Scenario: 绑定服务不可改地址/删除
- GIVEN 实例已有用户 Key 绑定
- WHEN 修改该实例 baseUrl 或删除该实例
- THEN 返回 409 且不产生变更。

#### Scenario: Chat 绑定的服务不可停用/删除
- GIVEN Chat 应用配置的 `magpieServiceId` 指向某 Magpie 服务
- WHEN 管理员停用或删除该服务
- THEN 返回 409 并提示先在 `/apps/chat` 改绑其它已启用的服务。

#### Scenario: 首个服务始终默认
- GIVEN 系统中尚无任何 Magpie 服务
- WHEN 管理员创建第一个服务且请求传 `isDefault:false`
- THEN 该服务仍被保存为 `isDefault:true`；控制台创建弹窗在无实例时默认显示「设为默认服务」为开。

#### Scenario: 停用后清空 Web Key
- GIVEN 已停用且未被 chat 绑定的 Magpie 实例
- WHEN 管理员调用 `PUT /api/apps/magpie/services/{id}` 传 `clearWebKey:true`
- THEN 返回 200、`webKeyConfigured:false` 且 `enabled:false`；随后不带新 Key 直接启用返回 400。

### Requirement: 用户分组默认值与并发批量下发

Hive SHALL 在迁移中内置三个分组：普通组（`defaultBalanceCents=0`、`concurrency=4`）、VIP 组
（`1000`、`6`）、SVIP 组（`10000`、`10`）。管理员调用 `PUT /api/apps/magpie/groups/{key}` 修改
分组时，传入 `concurrency` MUST 对组内每一个用户 Key 调用 Magpie `concurrency-key` 批量更新
`maxConcurrency` 并返回 `{total,succeeded,failed[]}` 逐项结果（部分失败不阻断其它用户）；修改
`defaultBalanceCents` MUST 只影响之后新绑定的用户。

#### Scenario: 修改并发批量下发
- GIVEN 普通组内有 2 个用户 Key
- WHEN 管理员修改普通组 `concurrency=8`
- THEN 两个 Magpie Key 的 `maxConcurrency` 都被更新为 8，返回 total=2、succeeded=2。

#### Scenario: 部分失败逐项报告
- GIVEN 组内某个用户 Key 在 Magpie 侧调用失败
- WHEN 修改分组并发
- THEN 返回 `failed` 含该用户与原因，其它用户仍成功更新。

### Requirement: 用户专属 Key 绑定与余额分发

Hive SHALL 记录每个用户唯一的专属 Magpie Key 绑定（加密保存 Key、分组、余额上限 `balanceCents`）。
管理员查询绑定 MUST 只返回掩码；调整绑定 MUST 同步 Magpie 并发（`concurrency-key`）、total cost
上限（`limit-key`）与 on/off（`off-key`：余额≤0 置 off，>0 置 on），Magpie 调用或 DB 事务失败时
MUST 回滚到先前网关设置（concurrency/cost/off）。批量分发余额 MUST 按 `groupKey` 或 `accountIds`
二选一，`mode=add` 累加、`mode=set` 设值并逐用户返回成功/失败；DB 事务失败时 MUST 回滚已改的
网关上限与 on/off 状态。

#### Scenario: 向分组分发余额
- GIVEN 普通组有 2 个用户 Key，当前余额上限 $0 且 Key 为 off
- WHEN 管理员 `grant` `groupKey=normal, amountCents=500, mode=set`
- THEN 两个 Magpie Key 的 total cost 上限变为 5.00 且置为 on，Hive 绑定余额变为 500 分，返回 succeeded=2。

#### Scenario: 累加与上限校验
- GIVEN 某用户 Key 在 $5.00 上限基础上
- WHEN 管理员 `grant` `accountIds=[user], amountCents=750, mode=add`
- THEN 该用户余额上限变为 7.50、Magpie limit 同步更新且 Key 保持 on；超过上限（$1,000,000.00）的用户返回失败项。

#### Scenario: $0 默认额度禁止消费
- GIVEN 普通组默认 `defaultBalanceCents=0`
- WHEN 用户首次绑定创建 Magpie Key
- THEN Magpie Key 被设置最小正数 total cost 上限（0.0001）并被置为 off。

#### Scenario: 绑定更新失败回滚网关设置
- GIVEN 某用户 Key 当前并发 8、余额上限 $0 且为 off
- WHEN 管理员调整其分组为 vip（并发 6、默认 $10）但后续 Magpie 调用失败
- THEN 返回 502，且该 Magpie Key 的 concurrency 与 on/off 被恢复。

#### Scenario: 余额分发落库失败回滚网关上限
- GIVEN 某用户余额上限 $5.00 且 Key 为 on
- WHEN 批量分发累加 $1 在写数据库/审计阶段失败（事务回滚）
- THEN Hive 绑定余额保持 500 分，Magpie cost 上限恢复为 $5.00 且 on/off 恢复。

#### Scenario: 分发到零余额置 off
- GIVEN 某用户 Key 当前余额 $5 且为 on
- WHEN 管理员 `grant` `amountCents=0, mode=set`
- THEN Magpie Key 被置为 off，total cost 上限保留最小正数。

#### Scenario: 同名 Key 仍按掩码匹配
- GIVEN Magpie 已存在同名旧 Key `alice`
- WHEN `add-key` 新增同名 Key 并返回新 secret
- THEN 客户端按掩码匹配到新 Key 的 id，而不是按名称返回旧 Key。

### Requirement: 控制台 Magpie 管理页与 CLI 投影

Hive 控制台 SHALL 在「应用」导航组提供仅管理员可见的 `/apps/magpie` 页面，维护实例（含 Web Key
只写掩码回显与连通性测试）、分组（并发批量下发结果、默认额度）、用户 Key 绑定与批量余额分发。
OpenAPI 与 CLI 投影 MUST 覆盖全部 Magpie 管理操作（admin 受众，写操作为破坏性确认），并新增
`hive magpie services|groups|bindings|accounts|balances` 子命令；CLI MUST NOT 回显 Web Key 明文。

#### Scenario: CLI 创建服务与分发余额
- GIVEN 管理员登录 CLI
- WHEN 运行 `hive magpie services create --slug ... --web-key-file ... --yes` 与
  `hive magpie balances grant --group normal --amount-cents 500 --mode add --yes`
- THEN 请求体包含对应字段且输出只含掩码，未带 `--yes` 时拒绝且不发请求。
