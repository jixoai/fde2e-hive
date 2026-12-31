# account-attributes — 通用账号属性表与交易密码 verifier 落服务端

## 背景（Owner 2026-12-31 裁决）

交易密码 verifier 目前存在 chat 客户端 localStorage。Owner 裁决迁到服务端通用账号属性表：
- `account.fde2e.com` = 用户信息（账号域用户自助面），`hive.fde2e.com` = 企业管理端；属性 API 挂
  accounts 用户自助面 `/api/me/attributes`（现有 `/api/me/*` 属 accounts audience）。
- 数据表 `account_attributes(account_id, key, value jsonb, created_at, updated_at)`，主键
  `(account_id, key)`，账号删除级联；`trade_password` 是第一个属性（通用表；写入端 allowlist
  当前仅 `trade_password`）。
- `trade_password` value = 客户端算出的 PBKDF2 verifier（绝不存明文/KEK）：
  `{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":600000,"salt":"fde2e-trade-verifier-v1:<accountId>","hash":"<base64url(32B) 43 chars>"}`；
  服务端校验 shape（v/alg/iterations 100000..2000000/salt 严格绑定 accountId/hash 43 字符
  base64url 32 字节/无未知字段/序列化 ≤4096 字节），任何不符 400 `E_VALIDATION` 带 location。
- 客户端本地校验不变：服务端只下发/保存 verifier，确认交易时客户端本地 verify 后调 confirm；
  确认接口无改动。

## 范围

- 迁移 `0058_account_attributes.sql`：建表 + key 格式与 value 大小 CHECK；Down DROP TABLE。
- 后端 API（`server/internal/httpapi/account_attributes.go` + `internal/db/queries/account_attributes.sql`）：
  `GET /api/me/attributes`、`GET/PUT/DELETE /api/me/attributes/{key}`；huma OperationID
  `me-attributes-list` / `me-attribute-get` / `me-attribute-put` / `me-attribute-delete`。
- 鉴权：同时接受 accounts 浏览器 cookie 会话与 chat Bearer 令牌（`chat_sessions`）；**仅
  `/api/me/attributes` 前缀**放行 chat Bearer，其它 `/api/me/*` 不放宽；banned/mustChange/
  chat external app gate 生效；PAT/CLI 机器凭据 403。
- CORS/origin：chat.fde2e.com 跨源调用 `/api/me/attributes`（originGuard + chatCORSMiddleware
  含 OPTIONS 204）；account/hive vhost 已有 `location /api/` 反代，无 nginx 改动。
- 审计 `account_attribute.set` / `account_attribute.delete`（meta 只含 attributeKey/valueBytes/
  deleted，绝不记 value/hash）；humanize 中文标签；audit 读侧 allowlist 补 attributeKey/valueBytes/deleted。
- CLI 元数据：4 个 OperationID 为 browser-only（reason 说明账号属性是用户端个人数据面含交易密码
  verifier，CLI 机器凭据不得代持）；OpenAPI 重生成 + `spec check` + `hive gen --check` +
  `spec lint-cli`。
- 文档：`server/docs/contract.md` §5.2；本 change 的 specs delta（accounts）。

## 非目标

- 不改 `/api/chat/points/transfers/{id}/confirm` 与客户端交易密码本地校验流程。
- 不开放除 `trade_password` 外的属性 key（allowlist 表就绪，后续按需增量开放）。
- 不建管理员读取/写入账号属性的面（属性是本人数据；管理端如需审计只读审计事实）。

## 验收

- 迁移 Up/Down 测试（key/salt/size 约束、级联删除）；httpapi 集成测试覆盖 cookie 会话 CRUD、
  chat Bearer 可读写、未知 token/过期 401、hive cookie 403、banned/mustChange 拒绝、PAT 403、
  非法 key、shape 各类非法（v/alg/iterations/salt/hash/未知字段/超大/缺 value）且不落库、
  跨账号隔离、DELETE 幂等、审计 meta 不含 value/hash、其它 `/api/me/*` 不接受 chat Bearer、
  CORS 预检与 originGuard。
- 门禁：build/vet、`go test ./internal/db`、`./internal/humanize`、`./internal/config`、
  spec check、cli gen --check、spec lint-cli、`openspec validate account-attributes --strict`。
