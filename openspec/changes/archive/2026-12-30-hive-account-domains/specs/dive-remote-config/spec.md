# dive-remote-config Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 配置档管理

Hive SHALL 为已登录账号提供配置档 CRUD 与「另存为设备私有副本」；配置档分
`shared`（账号共享）与 `device`（绑定单设备）两种 scope。Dive 作为产品应用 SHALL 受应用目录
发布状态与账号 realm 约束：按 app-catalog 状态×realm 矩阵，应用处于可用状态（`internal_only`
对 internal、`beta` 对名单内主体/组织、`public_on` 对具授权账号）且账号 realm 允许时，会话与
设备凭据方可创建/读取/更新/同步配置档；不可用或 `public_off` 对 external 时 MUST 拒绝并提供
可读错误，同时写审计。internal 员工在 `public_off` 下仍可按能力使用/管理。

#### Scenario: 共享保存同步多设备
- GIVEN 设备 A 与 B 使用同一 shared 配置档
- WHEN 设备 A 以 `mode=shared` 保存新 config
- THEN 配置档 version + 1，账号 revision + 1；设备 B 下一次 sync 返回新配置。

#### Scenario: 另存副本只给当前设备
- GIVEN 设备 A 与 B 都在 shared 档 P
- WHEN 设备 A 以 `mode=copy` 保存
- THEN 新建 device 档 P'（deviceId=A）并设为 A 的 activeProfile；B 仍使用 P。

#### Scenario: 跨账号/跨设备隔离
- GIVEN 账号 X 的 device 档绑定设备 A
- WHEN 账号 Y 或同账号的设备 B 读取/选择/更新该档
- THEN 返回 404，不泄露配置或密钥。

#### Scenario: 应用状态或 realm 不允许时拒绝访问

- GIVEN Dive 应用为 public_off 或当前账号不在 beta 名单/realm 可见范围
- WHEN 客户端调用配置档列表/保存/同步接口
- THEN 返回可读停止服务或不可用错误；不创建或修改配置档，写审计

## ADDED Requirements

### Requirement: Dive 作为产品应用与停止服务

Dive 远程配置 SHALL 归为产品应用并纳入应用目录发布状态模型：需要 Token 或设备凭据访问，
Token scope 仍为 `dive:read` / `dive:write`（不新增 scope），设备 secret 隔离规则
（`X-Dive-Device-Secret` 恒定时间比对、404 不泄露存在性、浏览器 owner 会话全权）保持不变。
应用置为 `public_off`（停止对用户开放）时 MUST 拒绝 external 新设备注册、同步与配置档读写并
返回可读停止服务错误（403），不删除既有数据，写审计（含受影响 external 账号/设备计数）；
恢复 `public_on` 后既有 external 设备可重新同步。internal 员工仍可按能力管理与使用。

#### Scenario: 停止服务拒绝新设备注册与同步

- **WHEN** 管理员将 Dive 置为 `public_off` 后外部客户端发起设备注册或 sync 请求
- **THEN** 返回可读停止服务错误；不新增设备、不返回配置或密钥明文，写审计

#### Scenario: 既有设备按策略处理

- **WHEN** Dive 停止服务时已有绑定设备与既有 dive:read/dive:write 令牌
- **THEN** 既有设备同步/续连按文档化策略被拒绝或失效并记录审计；设备凭据隔离与 404 语义不变
