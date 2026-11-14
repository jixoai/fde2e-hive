# Proposal: hive-cli-admin-ops

## Why

CLI Phase 2 本地全链 E2E（2026-11-14，一次性 PG + `hive serve`）暴露三处「命令存在但走不通」的完备性缺陷：

1. **`hive endpoints set-turn` 路径与文档不符**：README 迁移表与覆盖矩阵写明
   `hive endpoints set-turn`，实现却把它挂在 `endpoints bandwidth` 之下——按文档操作得到
   `unknown flag: --kbps`，命令不可达。
2. **invites/settings 对 CLI 永远 403**：服务端 `requireAdminConsole` 拒绝一切机器凭据
   （保留 Node adminGuard 语义：泄露的 PAT 不能改全局策略），而 CLI 的唯一凭据类型就是
   CLI 令牌（PKCE 换票所得 PAT）——即管理员用 CLI 也永远无法执行 `invites`/`settings`。
   且 CLI 的 403 文案还引导「用管理员账号 `hive auth login`」，该路径实际无效（误导）。
3. **`total=` 上屏噪声**：`GET /api/tokens` 契约只有 `items,total`，但 CLI 的
   `decodeItems` 在所有列表统一附打 `page=0 pageSize=0`（零值假字段）。

## What Changes

1. **服务端：`api_tokens.issued_via`**
   - 迁移 0014：`issued_via text NOT NULL DEFAULT 'self_service' CHECK (issued_via IN ('self_service','cli'))`。
   - CLI 换票腿（`cliExchange`）签发时写 `'cli'`；`POST /api/tokens` 等自服务通道保持 `'self_service'`。
   - `requireAdminConsole`：**admin 角色的 CLI 签发令牌**放行；self_service PAT 依旧拒绝
     （「泄露的自助 PAT 不能改全局策略」语义不变）。CLI 令牌的铸造就经过管理员浏览器
     会话明文批准且全程审计，是更强的同意信号。
2. **CLI：路径与输出修正**
   - `set-turn` 提升为 `hive endpoints set-turn`（对齐 README/覆盖表）。
   - `decodeItems` 只上屏服务端契约**实际存在**的字段（tokens 列表不再打印 `page=0`）。
3. **文档对齐**：README、覆盖矩阵注释与实现逐字一致；E2E 简报模板补本组用例。

## Impact

- 服务端：迁移 0014、sqlc 查询/生成物、`security_cli.go`、`security.go`（guard）、测试。
- CLI：`endpoints.go` 注册结构、`resources.go` `decodeItems`、相关测试。
- 安全边界：invites/settings 从「仅浏览器会话」放宽为「浏览器会话 ∪ admin 角色的 CLI 令牌」；
  自服务 PAT、非 admin 令牌不受影响。

## Non-Goals

- 不引入 per-scope 的 admin 授权细分（scope 白名单不变）。
- 不在令牌 DTO 上暴露 `issued_via`（契约零变更；未来控制台展示另立）。
- 不改浏览器会话面白名单（P9 范畴）。
