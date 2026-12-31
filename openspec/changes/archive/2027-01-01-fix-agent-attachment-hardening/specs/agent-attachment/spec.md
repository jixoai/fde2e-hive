# agent-attachment Specification (delta: fix-agent-attachment-hardening)

## MODIFIED Requirements

### Requirement: 挂靠令牌的签发、轮换、撤销与界面

受托人 SHALL 可凭有效挂靠关系为该 AI 员工签发或轮换一枚 `api_tokens` 记录：令牌 owner MUST 为该 AI 员工账号，`issued_via=attachment`，`attachment_id` 指向挂靠记录，明文 MUST 仅在签发/轮换响应中出现一次；同一挂靠至多一枚有效令牌，轮换 MUST 吊销旧令牌后签发新令牌。作用域 MUST 为白名单子集（MUST 排除 `tokens:read`/`tokens:write`）且逐请求与该 AI 员工当前有效能力取交集，不得提权；挂靠令牌与由其换来的令牌会话 MUST NOT 经 `POST /api/tokens` 创建新的自服务令牌。挂靠令牌 MUST 不出现在 AI 员工自服务 `GET /api/tokens` 列表与吊销面；撤销挂靠或到期 MUST 立即吊销关联令牌并终止由其建立的令牌会话。签发/轮换/撤销 MUST 落审计（不含明文/哈希）。hive 管理端 SHALL 提供 admin 挂靠管理等界面与受托人自助视图，均覆盖五态。挂靠令牌（`issued_via=attachment` 的机器令牌）豁免首登强改密门，HTTP 业务端点与 `/api/models/ws` MUST 共用同一豁免谓词（`mustChangeExempt`）。

#### Scenario: 签发挂靠令牌

- **WHEN** 有效挂靠的受托人以浏览器会话调用 `POST /api/agent-attachments/{id}/token {scopes?, expiresInDays?}`
- **THEN** 为其 AI 员工创建 `issued_via=attachment` 的 `api_tokens`，响应一次性返回明文与前缀，列表仅回显前缀；写 `agent.attachment.token.issue` 审计（含 attachmentId/agentAccountId/tokenId/scopes/expiresAt）

#### Scenario: 作用域与能力取交集

- **WHEN** 受托人请求的 scopes 超出白名单，或 AI 员工缺少某能力而令牌声明对应 scope
- **THEN** 越界 scope 返回 400 `E_VALIDATION`；有效 scope 仍以 AI 员工当前有效能力为上限，能力被回收后对应请求按既有规则被拒（403）

#### Scenario: 轮换使旧令牌失效

- **WHEN** 受托人调用轮换（`POST /api/agent-attachments/{id}/token/rotate`）且已有有效挂靠令牌
- **THEN** 旧令牌被吊销、新令牌一次性返回，旧令牌及其令牌会话立即 401；写 `agent.attachment.token.rotate` 审计

#### Scenario: 撤销挂靠与撤销令牌

- **WHEN** 受托人调用 `DELETE /api/agent-attachments/{id}/token` 或挂靠被撤销/过期
- **THEN** 对应令牌 `revoked_at` 置位、令牌会话立即失效，写 `agent.attachment.token.revoke` 审计；后续使用返回 401

#### Scenario: 受托人不能越权控制其他 AI 员工

- **WHEN** 受托人对自己未挂靠的 AI 员工账号调用挂靠令牌端点，或对已撤销挂靠调用
- **THEN** 返回 404/403，不签发令牌、不泄露该账号是否存在

#### Scenario: 管理员创建挂靠并取得快速登录链接

- **WHEN** admin 在员工详情/挂靠管理为某 AI 员工添加受托人并签发挂靠令牌
- **THEN** 页面一次性展示令牌明文（关闭后不可再见）与快速登录链接复制按钮（accounts/hive/mail）；列表显示前缀/作用域/到期/最近使用，刷新后仅剩前缀；支持撤销挂靠、轮换与撤销令牌

#### Scenario: 受托人自助视图与放弃挂靠

- **WHEN** 受托人（human 或 agent，非 admin）打开「挂靠的 AI 员工」
- **THEN** 仅看到自己有效挂靠的 AI 员工与令牌状态，可轮换或放弃挂靠；MUST NOT 看到他人挂靠或管理员管理入口

#### Scenario: 五态与权限不足

- **WHEN** 无挂靠、加载中、请求失败、非 admin 直接访问管理页或缺少访问权限
- **THEN** 分别呈现空态引导（「还没有挂靠的 AI 员工」+ 添加）、骨架、可重试错误态、权限不足态（不发起越权请求），无横向溢出

#### Scenario: 挂靠令牌豁免首登强改密门（HTTP 与 WS 同口径）

- **WHEN** 属主 AI 员工 `mustChangePassword=true` 且持有效挂靠令牌，以该 Bearer 调用 HTTP 业务端点（如 `/api/mail/webmail/*`、`/api/models/profiles`）或 `GET /api/models/ws`
- **THEN** 均按令牌作用域正常放行（200 / WS 建连）；同一账号的自助类 PAT 与人类 must_change PAT 仍返回 403 `E_PASSWORD_CHANGE_REQUIRED`；由该令牌换来的 token 登录 cookie 会话保持豁免且同样通过

#### Scenario: 挂靠令牌与令牌会话不能铸造新自服务令牌

- **WHEN** 以挂靠令牌 Bearer 或由其换来的令牌登录会话请求 `POST /api/tokens`
- **THEN** 返回 403 可读错误「挂靠令牌不能创建新的 API 令牌」/「令牌会话不能创建新的 API 令牌」；`GET /api/tokens` 不列 attachment 令牌，`DELETE /api/tokens/{id}` 对挂靠令牌（含调用者自己的）返回 404
