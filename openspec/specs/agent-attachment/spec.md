# agent-attachment Specification

## Purpose
AI 员工挂靠：把缺少人权的 AI 员工账号挂靠给另一个 internal 账号（human 或 agent）使用；挂靠关系即受托人获得该 AI 员工 API 令牌（控制权）的唯一授权，可撤销、可过期、可审计、不可传递。

## Requirements

### Requirement: AI 员工挂靠关系模型与边界

AI 员工挂靠 SHALL 以 `agent_attachments` 表承载：委托方 `agent_account_id` MUST 是 `realm=internal`、`actor_kind=agent`、`status=active` 的账号，受托方 `mentor_account_id` MUST 是另一个 `realm=internal`、`status=active` 的账号（human 或 agent）；同一对 (agent, mentor) 至多一条 active 记录。关系 SHALL 为多对多、可带 `expires_at`、可撤销、不可传递（受托人不得控制其受托人挂靠的 AI 员工）。创建 MUST 仅由 internal human admin 经 `POST /api/admin/agent-attachments` 完成；撤销 MUST 由 admin 或受托人发起并与审计同事务。

#### Scenario: 管理员把 AI 员工挂靠给人类或 AI 员工

- **WHEN** internal admin 调用 `POST /api/admin/agent-attachments {agentAccountId, mentorAccountId, expiresAt?}`，双方均为 active internal 账号且 agent 为 actor_kind=agent
- **THEN** 创建一条 active 挂靠记录并写 `agent.attachment.create` 审计（含 agentAccountId/mentorAccountId/expiresAt），受托人获得对该 AI 员工的挂靠管理权

#### Scenario: 非管理员或非法挂靠被拒

- **WHEN** 非 admin 会话（含受托人本人、agent 账号）调用创建挂靠接口，或把 human/external/banned 账号作为被挂靠对象、把 external 作为受托方、或自我挂靠、或重复挂靠同一对
- **THEN** 返回 403/400/409，不写入记录，失败写审计且不泄露其他账号资料

#### Scenario: 多对多与不可传递

- **WHEN** AI 员工 A 同时挂靠给受托人 B 与 C，受托人 B 又挂靠 AI 员工 D
- **THEN** B 只能控制 A（及 D），MUST NOT 因 B 控制 A 而获得对 C 所挂靠 A 的额外控制或对 C 的控制；C 的挂靠不受影响

#### Scenario: 撤销与过期使控制失效

- **WHEN** admin 或受托人撤销一条挂靠，或该挂靠的 `expires_at` 已过
- **THEN** 该委托不再被视为有效（签发/轮换/查看令牌均被拒），关联挂靠令牌被吊销，写 `agent.attachment.revoke` 审计

### Requirement: 挂靠令牌的签发、轮换、撤销与界面

受托人 SHALL 可凭有效挂靠关系为该 AI 员工签发或轮换一枚 `api_tokens` 记录：owner MUST 为该 AI 员工，`issued_via=attachment`，`attachment_id` 指向挂靠记录，明文仅签发/轮换响应一次；同一挂靠至多一枚有效令牌，轮换 MUST 吊销旧令牌后签新令牌。作用域 MUST 为白名单子集（排除 `tokens:read`/`tokens:write`）并与 AI 员工当前能力取交集，不得提权；挂靠令牌与其 URL 令牌身份 MUST NOT 经 `POST /api/tokens` 铸造新令牌，且不进属主 `GET /api/tokens` 列表与吊销面；撤销/到期 MUST 立即吊销令牌并使其 URL 令牌身份失效。签发/轮换/撤销落审计（不含明文/哈希）。hive 管理端 SHALL 提供 admin 挂靠管理与受托人自助视图（五态）。挂靠令牌豁免首登强改密门，HTTP 与 `/api/models/ws` MUST 共用 `mustChangeExempt` 谓词。

#### Scenario: 签发挂靠令牌

- **WHEN** 有效挂靠的受托人以浏览器会话调用 `POST /api/agent-attachments/{id}/token {scopes?, expiresInDays?}`
- **THEN** 为其 AI 员工创建 `issued_via=attachment` 的 `api_tokens`，响应一次性返回明文与前缀，列表仅回显前缀；写 `agent.attachment.token.issue` 审计（含 attachmentId/agentAccountId/tokenId/scopes/expiresAt）

#### Scenario: 作用域与能力取交集

- **WHEN** 受托人请求的 scopes 超出白名单，或 AI 员工缺少某能力而令牌声明对应 scope
- **THEN** 越界 scope 返回 400 `E_VALIDATION`；有效 scope 仍以 AI 员工当前有效能力为上限，能力被回收后对应请求按既有规则被拒（403）

#### Scenario: 轮换使旧令牌失效

- **WHEN** 受托人调用轮换（`POST /api/agent-attachments/{id}/token/rotate`）且已有有效挂靠令牌
- **THEN** 旧令牌被吊销、新令牌一次性返回，旧令牌及其 URL 令牌身份下一次请求立即 401；写 `agent.attachment.token.rotate` 审计

#### Scenario: 撤销挂靠与撤销令牌

- **WHEN** 受托人调用 `DELETE /api/agent-attachments/{id}/token` 或挂靠被撤销/过期
- **THEN** 对应令牌 `revoked_at` 置位、URL 令牌身份立即失效（401），写 `agent.attachment.token.revoke` 审计

#### Scenario: 受托人不能越权控制其他 AI 员工

- **WHEN** 受托人对自己未挂靠的 AI 员工账号调用挂靠令牌端点，或对已撤销挂靠调用
- **THEN** 返回 404/403，不签发令牌、不泄露该账号是否存在

#### Scenario: 管理员创建挂靠并取得快速登录链接

- **WHEN** admin 在员工详情/挂靠管理为某 AI 员工添加受托人并签发挂靠令牌
- **THEN** 页面一次性展示令牌明文（关闭后不可再见）与快速登录链接复制按钮（accounts/hive/mail，均为 `?token=` 形态；文案说明令牌保留在地址栏作为凭证、同一浏览器可同时打开多个 AI 员工链接）；列表显示前缀/作用域/到期/最近使用，刷新后仅剩前缀；支持撤销挂靠、轮换与撤销令牌

#### Scenario: 受托人自助视图与放弃挂靠

- **WHEN** 受托人（human 或 agent，非 admin）打开「挂靠的 AI 员工」
- **THEN** 仅看到自己有效挂靠的 AI 员工与令牌状态，可轮换或放弃挂靠；MUST NOT 看到他人挂靠或管理员管理入口

#### Scenario: 五态与权限不足

- **WHEN** 无挂靠、加载中、请求失败、非 admin 直接访问管理页或缺少访问权限
- **THEN** 分别呈现空态引导（「还没有挂靠的 AI 员工」+ 添加）、骨架、可重试错误态、权限不足态（不发起越权请求），无横向溢出

#### Scenario: 挂靠令牌豁免首登强改密门（HTTP 与 WS 同口径）

- **WHEN** 属主 AI 员工 `mustChangePassword=true` 且持有效挂靠令牌，以该 Bearer 调用 HTTP 业务端点（如 `/api/mail/webmail/*`、`/api/models/profiles`）或 `GET /api/models/ws`
- **THEN** 均按令牌作用域正常放行（200 / WS 建连）；同一账号的自助类 PAT 与人类 must_change PAT 仍返回 403 `E_PASSWORD_CHANGE_REQUIRED`；以 URL 令牌（`X-Hive-Token` 或 GET query `token`）访问同样豁免

#### Scenario: 挂靠令牌与 URL 令牌身份不能铸造新自服务令牌

- **WHEN** 以挂靠令牌 Bearer 或 URL 令牌身份请求 `POST /api/tokens`
- **THEN** 返回 403 可读错误「挂靠令牌不能创建新的 API 令牌」/「令牌登录身份不能创建新的 API 令牌」；`GET /api/tokens` 不列 attachment 令牌，`DELETE /api/tokens/{id}` 对挂靠令牌（含调用者自己的）返回 404

### Requirement: AI 员工默认挂靠到 HiveOwner

新建内部 AI 员工（`actorKind=agent`）SHALL 默认挂靠到 HiveOwner：解析顺序为 `HIVE_ADMIN_USERNAME` 指定的 active internal human admin，不存在时回退最早创建的 active internal human admin，仍不存在则跳过不失败。默认挂靠与建号同事务，`expires_at` 为空、`created_by` 为操作人，写 `agent.attachment.create` 审计（`auto:true`、`reason:default_owner`）。contact-hub 自动建的 AI 员工 SHALL 幂等确保同一挂靠。迁移 0061 SHALL 为存量 AI 员工回填默认挂靠（已有有效对不重复）并可逆。

#### Scenario: 管理员开号创建 AI 员工自动挂靠

- **WHEN** internal admin 调用 `POST /api/admin/accounts {actorKind:"agent"}`，且系统存在 active internal human admin
- **THEN** 新账号在同一事务内获得一条指向默认管理员的 active 挂靠（`expires_at NULL`、`created_by`＝操作人），并写 `agent.attachment.create` 审计（meta 含 `auto:true`、`reason:"default_owner"`、`agentAccountId`、`mentorAccountId`、`attachmentId`、`operatorId`）；响应形状不变

#### Scenario: 默认管理员解析顺序

- **WHEN** 配置了 `HIVE_ADMIN_USERNAME` 且该用户名对应 active internal human admin，或该名字不存在/未配置
- **THEN** 优先取该管理员；不存在或不匹配时回退到最早创建（`created_at ASC, id ASC`）的 active internal human admin；没有任何合格管理员时跳过默认挂靠且建号仍然成功

#### Scenario: contact-hub AI 员工幂等挂靠

- **WHEN** contact-hub 首次或再次确保其 AI 员工账号（`ensureAgentAccount`）且存在 active internal human admin
- **THEN** 以 `INSERT ... ON CONFLICT (agent_account_id, mentor_account_id) WHERE revoked_at IS NULL DO NOTHING` 幂等确保挂靠到最早 active internal human admin；仅实际插入时写一条 `agent.attachment.create` 审计（actor `contact`）；无管理员时静默跳过

#### Scenario: 存量 AI 员工回填且不重复

- **WHEN** 迁移 0061 在已有数据的库上执行 Up，库内存在 active internal human admin 与若干 `realm=internal AND actor_kind=agent` 账号，其中某对已有 active 挂靠
- **THEN** 以 `INSERT ... RETURNING` 捕获本次实际插入的 attachment id（临时表），为每个尚无该管理员有效挂靠的内部 AI 员工插入挂靠（`expires_at NULL`、`created_by NULL`），并仅对这批 id 逐条写 `agent.attachment.create` 审计（actor `migration:0061`、`reason:"default_owner_backfill"`、meta 含 `attachmentId/agentAccountId/mentorAccountId/source`）；已有有效对不重复；human/external 账号不动；其他受托方的既有挂靠保留；既存走 `created_by IS NULL` 的手工行不被写迁移审计；无管理员时整段跳过

#### Scenario: 迁移 Down 可逆

- **WHEN** 迁移 0061 执行 Down
- **THEN** 按 `actor_name='migration:0061'` 且 `event_type='agent.attachment.create'` 审计中的 `attachmentId` 精确找出本次迁移插入的挂靠行：先吊销其挂靠令牌（`api_tokens`），再删除这些行，最后清理 `migration:0061` 审计；任何手工挂靠（含 `created_by IS NULL` 的历史行）均保留；再次 Up 可重新回填出相同集合
