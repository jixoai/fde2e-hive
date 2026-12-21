# Design: feat-token-api-member-login

## 数据模型

- `token_api_codes.kind` + `member_account_id` 共享同一行底座：设备席位（`token_api_devices`）、
  模板参数（`params`/`secrets_sealed`/`template_id`）与模板批量应用、WS hub（access id 为 key）、
  Magpie 用量/服务代理都无需分叉。
- 成员行 `code_hash`/`code_sealed` 保留内部随机 TK 码（满足既有 NOT NULL 与扫描最小改动），
  但 `reveal` 检查 `kind=member` 返回 400，codes 专属端点也只允许 guest；成员只能经密码登录
  取得 `hm_` 令牌。
- `token_api_codes_member_uq (member_account_id) WHERE kind='member'` 保证一个成员账号全局只能
  在一个工作区启用一次（含 revoked 行），重复创建 409 并提示恢复原记录。

## 成员令牌与登录

- `POST /api/token-api/member/login` 公开匿名（加入 `publicAPIPaths`），复用
  `parseLoginIdentifier` / `GetAccountByIdentifier` / `verifyPassword` / `verifyDummyPassword` /
  `enforceLoginRateLimit` / `auditLoginFailure` 语义：未知账号或错密码统一 401；banned 与
  密码错误同响应；初始密码过期 403 `E_INITIAL_PASSWORD_EXPIRED`；`mustChangePassword` 403
  `E_PASSWORD_CHANGE_REQUIRED`；限流 429。
- 密码通过后再查 kind=member 的 access 行：不存在/revoked/所属工作区或成员账号非 active →
  403 可读「该成员账号尚未启用 Token API 或已注销，请联系管理员」（成员账号 banned 返回
  账号禁用提示；owner 工作区非 active 亦禁止登录）。
- 事务内锁 access 行，按既有席位语义绑定设备：首次插入 `token_api_devices`（超限 409 可读
  「设备席位已满」），已存在则恒定时间比对 `secret_hash`（不匹配 403）。随后 upsert
  `token_api_member_tokens`（同 access+device 替换旧令牌），明文 `hm_`+32 字节 base64url 只返回
  本次响应，库内只存 sha256；TTL 30 天；同事务写审计 `token-api.member.login`（accessId/
  memberAccountId/deviceId/name/platform/appVersion，绝无密码与令牌明文）。

## WebSocket

- `hello` 判定：`code` 为空且 `memberToken` 非空走成员分支；否则沿用 guest 分支。成员分支
  以 `sha256(memberToken)` 查未过期令牌 + access（kind=member/status=active）+ owner 与 member
  账号 active，要求 `deviceId == token.device_id`，校验已绑定设备 secret（不存在/不匹配返回
  `invalid_device_secret`，不新建席位），更新设备 last_seen 与 token last_used_at；错误码
  `invalid_member_token` / `member_revoked` / `account_banned` / `invalid_device_secret`。
- `welcome.data` 增加 `kind` 与 `member`（member 分支），保留 `code:{id,name}`（成员即 access）。
  席位/配置/用量/服务/revoke 4001/unbound 4003 全部复用现有 hub 逻辑。
- `tokenAPIWSSession` 增加可选 `memberAccountID`；`closeAccount` 同时匹配 owner 或 member
  账号，封禁成员账号时立即断开其在线会话。

## scope / CLI / 兼容性

- 成员管理沿用 `tokenapi:read` / `tokenapi:write` 与 owner/admin console 边界（自助 PAT 不可
  all=1、不可跨账号）。成员登录为 `public` 端点但写 browser-only CLI 理由（禁止 CLI 代持成员
  密码），登记 `x-hive-reason`。
- 既有 guest 授权码响应保持 `code` 对象与全部字段；新增 `kind`/`member` 字段向后兼容。
  `codes` 列表/详情/更新/注销/恢复/删除/模板解绑/reveal 仅针对 guest（member id 返回 404，
  reveal 400）。
- 模板批量应用 `codeId` 放宽为授权码或成员 access id，参数仍逐项独立绑定。
