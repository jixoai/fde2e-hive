# Proposal: feat-token-api-member-login

## Why

Token API 软件目前只支持「访客授权码」（管理员生成 TK 码、客户端用码+设备 secret 绑定），
企业成员无法用账号直接登录。Owner 要求在同一套设备席位、模板参数、WebSocket、用量/服务
底座上增加第二种启用方式：企业成员账号直接登录（members），与访客授权码（codes）并存，
共用 `token_api_codes` 行（`kind` 区分），允许破坏性变更但优先增量迁移。

## What Changes

1. 迁移 `0030_token_api_members.sql`：
   - `token_api_codes` 增加 `kind`（guest|member）与 `member_account_id`（CASCADE），
     约束 `(kind='member') = (member_account_id IS NOT NULL)`，全局唯一索引保证一个
     成员账号只能在一个工作区启用；member 行保留内部随机 TK 码（hash+sealed），永不 reveal。
   - 新表 `token_api_member_tokens`（`hm_` 设备令牌，仅存 sha256，30 天过期，
     同 (access_id, device_id) 重新登录替换）。
2. 后端成员管理：`/api/token-api/members` 列表/创建/详情/更新/注销/恢复/删除/解绑设备，
   权限与既有 codes 一致（owner 跨账号隔离、admin all=1、scope tokenapi:read/write、审计）。
3. 公共成员登录：`POST /api/token-api/member/login`（匿名公开、加入 publicAPIPaths），
   复用登录安全语义（identifier 用户名/邮箱、argon2、假哈希、限流、banned/初始密码过期/
   强制改密），校验成员 access active，绑定/校验设备席位并签发 30 天 `hm_` 令牌。
4. WebSocket 扩展：`hello` 支持 `memberToken`（与 `code` 分支互斥），校验令牌、设备 id、
   设备 secret 与 access/账号状态；`welcome.data` 增加 `kind` 与 `member`；`closeAccount`
   同时匹配 owner 与 member 账号（封禁成员账号立即断开）。
5. `reveal` 对 member 行返回 400 `E_VALIDATION`；codes 专属端点仅操作 guest；模板批量应用
   `items[].codeId` 接受 guest 授权码 id 或 member access id。
6. CLI 新增 `hive token-api members list/create/get/update/revoke/restore/delete/devices-delete`
   （`member/login` 为 browser-only 并写明理由）；重新生成 OpenAPI 与命令表；更新 README。
7. 规格：新增成员账号直接登录 Requirement，更新 token-api 规格（双入口/WS/scope/CLI）。

## Impact

- 规格：`openspec/specs/token-api/spec.md`（ADDED/MODIFIED）。
- 后端：`server/db/migrations/0030_token_api_members.sql`、`server/internal/httpapi/tokenapi.go`、
  `tokenapi_members.go`（新）、`tokenapi_ws.go`、`middleware.go`、`cli_operations.go`、
  `server/internal/humanize/humanize.go`、`tokenapi_test.go`/`tokenapi_members_test.go`。
- CLI：`cli/internal/cmd/tokenapi.go`、`tokenapi_members.go`（新）、测试、`cli/README.md`。
- 契约：`server/api/openapi.json`、`cli/internal/cmd/operations_generated.go`。
- 安全边界：成员令牌与设备 secret 只存 sha256；登录写审计只记元数据；reveal 拒绝成员行。
