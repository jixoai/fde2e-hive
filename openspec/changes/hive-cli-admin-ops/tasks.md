# Tasks: hive-cli-admin-ops

> 来源：CLI Phase 2 本地全链 E2E（2026-11-14）三处缺陷。执行顺序 A → B → V。
> 详细设计（含 E2E 复现环境）见 `design.md`。

## 交接现状（2026-11-14，wip 提交）

- 已完成：proposal/tasks/specs（api-tokens + hive-cli delta）/design.md 落盘；
  迁移 `0014_api_tokens_issued_via.sql` 草稿（**未应用、未验证**）。
- 未开始：A2–A4（sqlc / pat.go / session / guard / 测试）、B1–B3、V1–V2。
- E2E 环境：`cli/scripts/e2e/`（00-setup / 01-login / 10-chain + README）；
  本地运行目录 `/tmp/hive-cli-e2e`（含 `/tmp` 下第一轮日志可参考）。

## A. 服务端：CLI 令牌 `issued_via` 与管理面放行

- [ ] A1 迁移 `0014_api_tokens_issued_via.sql`：加列 + CHECK + 默认 `self_service`
      （草稿已入库；需应用并验证 down 段）
- [ ] A2 sqlc：`CreateAPIToken` 加参数；`sqlc generate` 零手改（调用点两处显式传值：
      security_cli.go→`cli`；security.go→`self_service`；ledger 测试 helper 补参）
- [ ] A3 鉴权：Snapshot 携带来源（pat.go inline SQL + session 常量）；
      `requireAdminConsole` 对 admin 角色 CLI 令牌放行（self_service 拒绝语义不变；注释同步）
- [ ] A4 测试：self_service PAT 触达 invites/settings → 403「不支持 API 令牌」；
      CLI 令牌 + admin → 200；CLI 令牌 + 非 admin → 403 角色错误；既有用例回归

## B. CLI：路径与输出修正

- [ ] B1 `set-turn` 提升为 `hive endpoints set-turn`（与 README/覆盖矩阵一致）+ 测试
- [ ] B2 `decodeItems` 只上屏契约实际存在的字段（tokens 列表不再 `page=0 pageSize=0`）+ 测试
- [ ] B3 README/覆盖矩阵注释与实现逐字对表

## V. 验证

- [ ] V1 本地全链 E2E 重跑全绿（干净 DB；含 invites/settings/set-turn 全链）
- [ ] V2 生产部署（迁移 + 二进制）后只读链复核；归档本 change
