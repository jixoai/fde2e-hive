# fix-session-audience-entry — Tasks

- [x] 1.1 后端 `meResponse` 增 `SessionAudience *string`（`sessionAudience`，nullable + enum accounts,hive）+ 非导出 helper `sessionAudienceValue(snap)`（空受众＝机器凭据 → nil）
- [x] 1.2 `server/docs/contract.md` §4.2 补 `sessionAudience` 字段与入口判定说明
- [x] 1.3 重新生成并校验：`spec emit`、`spec check`、`spec lint-cli`、`cli go run . gen --check`
- [x] 1.4 Go 测试 `TestMeSessionAudience`（accounts/hive 浏览器会话、机器凭据 null、生产复现 403）+ 回归 `TestSSOConsentAndExchange|TestMeWorkMailboxField|TestAccounts*`（临时库，跑完 DROP）
- [x] 2.1 `MeResponse` 增可选 `sessionAudience`；新增 `apps/web/src/lib/session-audience.ts`（`audienceMismatch`/`isMismatchedSession`，缺失/null fail-open）与单测
- [x] 2.2 `guards.tsx`：`RequireAuth` 与 `RedirectIfAuthenticated` 按入口受众判定，不匹配视为未登录，且不匹配时不走 mustChange/authorize 分支）
- [x] 2.3 `hive-login-page.tsx`：受众不匹配不视为已登录，展示「使用 FDE2E 账户登录」登录卡（不归位首页、不循环弹跳）
- [x] 2.4 前端测试：`guards.test.tsx`、`hive-login-page.test.tsx`、`session-audience.test.ts` 覆盖双入口 × 受众矩阵与生产症状（RequireAdmin 下不渲染 admin-content、不出现「加载失败」）
- [x] 3.1 门禁：web `pnpm typecheck`；目标与全量 vitest；`vp lint --ignore-pattern 'attic/**'` 基线对比；`pnpm audit:contrast`；`pnpm build`；后端 `gofmt -l .`/`go vet ./...`/`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`/临时库测试；`git diff --check`；`openspec validate fix-session-audience-entry --type change --strict --json` 0 issue
- [x] 3.2 独立子代理复核 → MERGE（VERDICT: MERGE，无 P0/P1；PR #55 squash f9f49e76；部署 go-202612312253）
