# accounts — delta

## MODIFIED Requirements

### Requirement: 账号属性（/api/me/attributes）

Hive SHALL 提供 accounts 用户自助面的通用账号属性表 `account_attributes(account_id, key, value jsonb,
created_at, updated_at)`（主键 `(account_id, key)`，账号删除级联），并经由 `/api/me/attributes` 读写本人属性；
写入端 MUST 用服务端 allowlist 限 key（首个 key 仅 `trade_password`），MUST 校验 value shape 后落库，
MUST 拒绝任何含明文密码/KEK 的输入形态。迁移 `0058_account_attributes.sql` MUST 建表并带 key 格式
（`^[a-z][a-z0-9_.-]{0,63}$`）与 value 序列化大小（≤4096 字节）CHECK，其 Down MUST 删除该表。
`/api/me/attributes` 前缀判定 MUST 单源；PUT 的 `hash` MUST 为规范 base64url（解码后重编码相等）；PUT 请求体
上限 MUST 为 8192 字节；含编码斜杠 `%2f`/`%5c` 或 `..` 段的 `/api` 路径 MUST 在入口被 400 拒绝
（`/api/apps/skills/skills/{name}` 的 `%2F` 单段技能名为既有唯一例外）；无效 cookie
且有效 chat Bearer 时 MUST 按无 cookie 回退 chat Bearer（既有回退语义写入契约）。

#### Scenario: 设置与读取 trade_password

- **WHEN** 已登录用户以 accounts 会话 cookie 或 chat Bearer 调用 `PUT /api/me/attributes/trade_password`，
  body 为合法 PBKDF2 verifier（v=1、alg=PBKDF2-HMAC-SHA256、iterations=600000、
  salt=fde2e-trade-verifier-v1:<本人 accountId>、hash 为 43 字符 base64url(32B)）
- **THEN** 返回 200 `{key,value,updatedAt}`；`GET /api/me/attributes/trade_password` 返回同值；
  `GET /api/me/attributes` 按 key 排序含该条；响应 `Cache-Control: no-store`

#### Scenario: 删除属性幂等

- **WHEN** 用户调用 `DELETE /api/me/attributes/trade_password`
- **THEN** 已存在时 200 `{ok:true,deleted:true}`、不存在时 200 `{ok:true,deleted:false}`；删除后 GET 为 404 `E_NOT_FOUND`

#### Scenario: verifier shape 校验拒绝且不落库

- **WHEN** PUT `trade_password` 的 value 违反 v≠1、alg 不符、iterations 非整数或不在 100000..2000000、
  hash 非 43 字符 base64url 或解码不等于 32 字节、含未知字段、或序列化 >4096 字节
- **THEN** 返回 400 `E_VALIDATION` 且 `technical.details[].location` 指向 `body.value.*`；随后 GET 仍为 404

#### Scenario: salt 绑定账号与跨账号隔离

- **WHEN** 用户 B 提交 salt 为 `fde2e-trade-verifier-v1:<A 的 accountId>` 的 verifier，或读取 A 已设置的属性
- **THEN** B 的 PUT 返回 400 `E_VALIDATION`；B 的 GET A 的属性返回 404；B 的列表不含 A 的属性

#### Scenario: 未开放 key 拒绝

- **WHEN** 用户对不在 allowlist 的 key（如 avatar、TRADE_PASSWORD、foo）调用 GET/PUT/DELETE
- **THEN** 返回 400 `E_VALIDATION`，不读写任何数据

#### Scenario: 鉴权——聊天令牌可读写属性、PAT 与越权被拒

- **WHEN** 携带 chat_sessions Bearer 访问 `/api/me/attributes`；携带已撤销/过期 token；携带
  hive-audience cookie；携带 PAT/CLI 机器凭据；banned 或 mustChangePassword 账号访问
- **THEN** chat Bearer 可读写本人属性；未知/过期 token 401；hive-audience cookie 403；PAT/CLI 机器
  凭据 403 `E_FORBIDDEN`（四个操作均拒）；banned 401、mustChangePassword 403 `E_PASSWORD_CHANGE_REQUIRED`

#### Scenario: chat Bearer 不放宽其它 /api/me/*

- **WHEN** 携带 chat Bearer 访问 `/api/me/orgs`、`/api/me/apps` 等其它 `/api/me/*`
- **THEN** 返回 401/403，不被接受（仅 `/api/me/attributes` 前缀允许 chat Bearer）

#### Scenario: 审计不含属性值

- **WHEN** 成功 PUT 或 DELETE 属性
- **THEN** `audit_events` 写入 `account_attribute.set` / `account_attribute.delete`，meta 仅含
  `attributeKey` / `valueBytes`（delete 为 `deleted`），不含 value/hash/verifier 任何字段；
  审计与业务写同事务

#### Scenario: 迁移与级联

- **WHEN** 应用 0058 Up 后账号删除，或执行 Down
- **THEN** 账号删除级联删除其全部属性行；非法 key 与超 4096 字节 value 被 DB CHECK 拒绝；Down 后表不存在
