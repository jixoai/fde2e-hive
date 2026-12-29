# token-api Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 成员账号直接登录（Token API members）

Hive SHALL 在既有 Token API 授权码底座上提供企业成员账号直接登录：成员 access 与访客授权码
共用 `token_api_codes` 行（`kind='guest'|'member'`）、设备席位、模板参数、WebSocket、用量/
服务信息底座。一个成员账号全局 MUST 只能在一个工作区启用一条 member 记录（含 revoked 行，
重复创建 409 可读提示）；member 行 MUST 保留内部随机 TK 码但 UI/CLI 永不展示其明文
（`reveal` 返回 400 `E_VALIDATION`「成员账号没有授权码明文」）。Token API 成员 SHALL 映射
到外部 realm 的组织成员（`org_members`）：成员管理 SHALL 提供列表（仅 kind=member，管理员
all=1）、创建（目标账号必须存在且 active；非管理员只能为自己担任 owner/admin 的 active 组织
中 status=active 的 external 人类成员创建/管理成员 access，admin 可启用任意 active 的合适
账号）、详情、修改（名称/席位，不得低于已绑定设备数）、注销、恢复、删除与设备解绑，并写对应
审计事件（`token-api.member.*`，只记元数据）；组织角色 MUST NOT 换取 Hive 管理端权限。
公共登录端点 `POST /api/token-api/member/login` MUST 匿名可用（不走 session，加入
publicAPIPaths），复用统一账号登录安全语义（用户名或邮箱 identifier、argon2 校验与假哈希、
限流 429；未知账号/错密码统一 401「账号或密码错误」；banned 与凭据错误同响应；初始密码过期
403 `E_INITIAL_PASSWORD_EXPIRED`；`mustChangePassword` 403 `E_PASSWORD_CHANGE_REQUIRED`
并提示到 accounts.fde2e.com 统一改密，MUST NOT 硬编码 hive 域）；未启用或已注销 403 可读
「该成员账号尚未启用 Token API 或已注销，请联系管理员」；事务内绑定/校验设备席位（席位满
409 可读、deviceSecret 恒定时间比对），签发 30 天有效 `hm_` 成员设备令牌（库内只存 sha256，
同 (access_id, device_id) 重新登录替换旧令牌），返回 `{token, expiresAt, access}` 且
`Cache-Control: no-store`；成功审计 `token-api.member.login` 只记元数据（禁止密码/令牌
明文）。TokenAPI 作为产品应用 SHALL 受应用目录发布状态与 realm 约束：停止服务或 beta 名单外
时拒绝外部客户新登录、新设备 WS 握手并展示可读停止服务状态，既有设备按文档化策略处理并审计。

#### Scenario: 成员启用与隔离

- GIVEN 组织 A 的 owner/admin 账号 P 名下有 active external 组织成员 M，另有他人账号/组织 B
- WHEN P 用 M 的用户名创建成员 access（默认 maxDevices=3）
- THEN 返回 201 `{member: {... kind:"member", member:{accountId,username,displayName}}}`；
  P 再次创建同一成员返回 409；P 用 B 或非所属组织的成员创建被拒绝；非 admin 的 all=1 返回
  403；另一账号读取/修改/注销/删除 M 的 access 返回 404。

#### Scenario: 成员登录换取设备令牌
- GIVEN 成员 M 的 access 为 active、未到期凭证且 `mustChangePassword=false`
- WHEN 客户端调用 `POST /api/token-api/member/login` 提交 M 的用户名/密码/deviceId/deviceSecret
- THEN 返回 200 `{token:"hm_...", expiresAt, access}`（no-store），库内 `token_api_member_tokens`
  只存 sha256，审计写入 `token-api.member.login` 且不含密码/令牌明文；同设备重复登录替换旧令牌；
  错误密码/不存在账号 401「账号或密码错误」；banned 401/403；`mustChangePassword=true` 403
  提示到 accounts 域改密；未启用/已注销 403 可读；deviceSecret 不匹配 403；席位已满 409 可读
  「设备席位已满」；高频失败 429；TokenAPI 停止服务或名单外返回可读停止服务错误。

#### Scenario: 成员 WS 全链路
- GIVEN 成员 M 已通过登录获得 memberToken 且 access 已应用模板参数
- WHEN 成员客户端以 `{type:"hello", memberToken, deviceId, deviceSecret}` 连接
  `GET /api/token-api/ws`
- THEN 首帧校验通过下发 `welcome`（`kind:"member"`、`member:{accountId,username,displayName}`、
  `code:{id,name}`、seats/config）；模板更新、批量应用、席位修改推送 `config`/`seats`；
  `service.query`/`usage.query` 按该成员 access 模板的 APIKEY 返回；注销收到 `revoked` 并以
  4001 关闭；解绑设备收到 `unbound` 并以 4003 关闭；封禁成员账号断开在线会话并拒绝新连接；
  伪造/过期令牌与 deviceSecret 不匹配被拒绝；同一 (access_id, device_id) 不可绕过 secret。

#### Scenario: TokenAPI 停止服务

- GIVEN 管理员将 TokenAPI 应用置为 public_off
- WHEN 外部客户调用成员登录或设备 WS 握手
- THEN 返回可读停止服务错误并拒绝新会话；已绑定设备的既定策略按文档化降级/断开并写审计

## ADDED Requirements

### Requirement: 成员启用与外部企业席位的映射

Token API 成员 SHALL 映射到外部 realm 的组织成员：非 admin 创建成员时目标 MUST 为当前账号担任 owner/admin 的 active 组织内 status=active 的 external human 成员；admin 可启用任意 active 的合适账号。成员账号的 realm 变更、封禁、删除或移出组织 MUST 使其成员 access 失效或断开，并写审计。

#### Scenario: 内部账号不能作为成员启用

- **WHEN** 非 admin 账号尝试启用 internal 员工或其他非所属组织成员为成员
- **THEN** 返回 403/400，不创建成员记录，写失败审计

#### Scenario: 组织成员移除后 access 失效

- **WHEN** 组织成员 M 被移出所属组织或账号被封禁后再连接成员 WS
- **THEN** 成员 access 被判定失效或在线连接被断开，后续登录被拒并写审计

### Requirement: TokenAPI 停止服务时的凭证处置

TokenAPI 应用置为 `public_off`（对外部停止服务）时 MUST：立即吊销全部 external 成员设备令牌、
断开在线 external 成员 WS（4001）、拒绝 external 成员登录与设备 WS 握手、拒绝 external 访问
guest 授权码/模板/REST/usage 接口（403 可读停止服务错误），并写审计（含受影响设备/令牌计数）；
internal 员工在 `public_off` 下仍可按能力管理/迭代（app-catalog 矩阵）。恢复 `public_on` 后既有
设备可重新登录；既有令牌不自动复活。

#### Scenario: 停止服务后设备重连被拒

- **WHEN** TokenAPI 停止服务后既有 external 成员设备尝试握手或续连，或客户端访问 guest 授权码/模板/usage 接口
- **THEN** 被可读停止服务错误拒绝，不继续下发配置；在线 external member WS 以 4001 断开；管理员可查询受影响设备与审计

#### Scenario: 停止服务不影响内部管理与迭代

- **WHEN** TokenAPI 为 public_off 且 internal admin 访问管理接口
- **THEN** 管理面仍可查看与配置；external 全部被拒
