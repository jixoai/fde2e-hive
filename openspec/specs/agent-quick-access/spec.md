# agent-quick-access Specification

## Purpose
AI 员工直达：受托方（mentor）通过浏览器会话获取自己挂靠的 AI 员工的确定性可推导挂靠令牌，从而以该 AI 员工身份免密直达 FDE2E 账号、Hive 管理端与工作邮箱；关系驱动而非管理员角色驱动。

## Requirements

### Requirement: 挂靠令牌可确定性推导

挂靠令牌明文 SHALL 由令牌行 id 与 `AUTH_SECRET` 确定性推导：HKDF-SHA256 隔离标签（salt `fde2e-hive/agent-quick-token`、info `v1`）导出 32 字节密钥，`hive_` + base64url(HMAC-SHA256(key, `attachment-token\x00`+tokenID))，长度 48 字符；数据库仍只存 `token_hash`。签发/轮换 SHALL 先由应用生成 UUIDv4 作为令牌 id 再按推导值落库。

#### Scenario: 推导结果稳定且按令牌区分

- **WHEN** 以同一 `AUTH_SECRET` 与同一令牌 id 两次推导，或以不同令牌 id 推导
- **THEN** 同一输入得到相同明文（`hive_` 前缀、48 字符、`tokenPrefixLength=12` 前缀一致）；不同令牌 id 得到不同明文；`hashSecret(plaintext)` 等于落库的 `token_hash`；`AUTH_SECRET` 为空或过短时返回配置错误（503/500 可读错误）而非使用空密钥

#### Scenario: 签发与轮换使用推导令牌

- **WHEN** 受托方或管理员经 `POST .../token` 签发或 `POST .../token/rotate` 轮换挂靠令牌
- **THEN** 新令牌 id 由应用侧 UUIDv4 生成并作为 `CreateAttachmentToken.id` 写入；明文等于按该 id 推导的值；响应一次性回显明文与前缀；列表仍只回显前缀

### Requirement: AI 员工直达端点与令牌自动确保

`GET /api/agent-quick-access` SHALL 仅接受 internal 浏览器会话（令牌会话、机器凭据、external 一律 403），按 `mentor_account_id=当前账号` 返回有效挂靠及可推导令牌，`Cache-Control: no-store`。同一事务内用 `FOR UPDATE` 串行：无有效令牌则签发（续期不晚于挂靠到期）；存在旧式随机令牌则升级轮换并写审计；重复调用幂等返回同一明文。明文与完整 URL MUST NOT 进入审计或日志。

#### Scenario: 受托方取回有效挂靠的直达令牌

- **WHEN** internal human 受托方以浏览器会话调用 `GET /api/agent-quick-access`，其名下有一条 active 未过期挂靠
- **THEN** 返回 `{items:[{id, agentAccountId, agentUsername, agentDisplayName, createdAt, expiresAt, quickLoginToken, quickLoginTokenPrefix, quickLoginTokenExpiresAt}]}`（按 `created_at DESC`），`Cache-Control: no-store`；响应不含 `token_hash`；该明文可作为 AI 员工 API 令牌使用（Bearer 或快速登录链接）

#### Scenario: 按 mentor 关系过滤而非 admin 身份

- **WHEN** 非 admin 受托方或无任何挂靠的 admin 调用 `GET /api/agent-quick-access`
- **THEN** 只返回 `mentor_account_id=当前账号` 的有效挂靠（无挂靠返回空 `items`）；admin 身份本身不带来他人的挂靠行；已撤销或已过期的挂靠不出现

#### Scenario: 旧式随机令牌升级与过期令牌续期

- **WHEN** 挂靠的有效令牌是旧式随机明文（`token_hash` 不等于按 id 推导值的哈希），或其令牌已过期但未吊销，或尚无令牌
- **THEN** 同一事务内吊销旧令牌（如存在）并签发推导令牌；旧随机令牌写 `agent.attachment.token.rotate` 审计（`reason:"quick_access_upgrade"`），无令牌/续期写 `agent.attachment.token.issue` 审计（`reason:"quick_access"`）；不晚于挂靠到期时间；连续两次调用返回同一明文且不新增令牌行或审计

#### Scenario: 权限不足与令牌会话拒绝

- **WHEN** 以 token-login 会话、Bearer 机器凭据或 external 账号调用 `GET /api/agent-quick-access`
- **THEN** 返回 403（浏览器会话限定 / 仅内部账号），不返回任何令牌；审计与响应中均不出现明文令牌或完整登录链接
