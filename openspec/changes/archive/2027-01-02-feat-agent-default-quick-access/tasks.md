# Tasks: feat-agent-default-quick-access

## S. 规格

- [x] S1 proposal + specs（agent-attachment ADDED 默认挂靠 / agent-quick-access ADDED / console-ux ADDED 直达入口）；`openspec validate feat-agent-default-quick-access --strict` 0 issues

## B. 默认挂靠

- [x] B1 `config.AdminUsername`（`HIVE_ADMIN_USERNAME`）→ `httpapi.Config.AdminUsername`；compose `api` 服务加 `HIVE_ADMIN_USERNAME: ${HIVE_ADMIN_USERNAME:-}`
- [x] B2 `httpapi` 默认管理员解析 helper（按用户名查 internal human admin active，回退最早 active internal human admin，无则 nil）
- [x] B3 `adminCreateAccount` 创建 internal agent 同事务写默认挂靠 + `agent.attachment.create` 审计（`auto:true`, `reason:"default_owner"`）
- [x] B4 contact-hub `ensureAgentAccount` 幂等确保挂靠最早 active internal human admin + 审计（无管理员跳过）；补 DB 测试
- [x] B5 迁移 `0061_agent_default_owner.sql`（Up 以 `INSERT ... RETURNING` 临时表仅对本次插入行写 `migration:0061` 审计；Down 按迁移审计 `attachmentId` 精确删行、先吊销迁移挂靠令牌并清理审计，保留手工行含 `created_by IS NULL`）+ `migration_agent_default_owner_test.go`

## B. 可推导挂靠令牌

- [x] B6 `endpointcrypto.DeriveAgentQuickTokenKey`（HKDF 隔离标签）+ `httpapi` 推导 helper（`hive_` + base64url(HMAC-SHA256(key, "attachment-token\x00" + tokenID))）
- [x] B7 `agent_attachments.sql`：`CreateAttachmentToken` 接受 `id`；`sqlc generate` 并提交生成物
- [x] B8 抽出共享挂靠令牌创建 helper；`issueAttachmentToken` 用派生令牌（application-side id）
- [x] B9 `GET /api/agent-quick-access`：浏览器会话 + internal；mentor 关系过滤；事务内 `FOR UPDATE` 确保/升级/续期派生令牌；幂等；响应 `no-store`；不记明文/完整 URL
- [x] B10 `cli_operations.go` 注册 `agent-quick-access-list` 为 browser-only（带 reason + `// hive-cli:ignore:` 注释）；`spec emit`/`spec check`/`spec lint-cli`；`cli gen`/`gen --check`
- [x] B11 服务端测试：派生单测 + mentor 自己可见并令牌可登录、非 mentor 空、非 internal 403、token-session/机器凭据 403、旧随机令牌升级轮换、过期令牌续期、幂等、撤销/过期挂靠排除、`no-store`、明文不入审计/日志

## W. 前端

- [x] W1 `lib/api.ts` `AgentQuickAccessItem/AgentQuickAccessResponse` + `api.agentQuickAccess()`
- [x] W2 `lib/hooks.ts` `useAgentQuickAccess({ enabled })`（retry false、错误兜底为空列表）；挂靠 mutation 失效它
- [x] W3 `nav-items.ts` `requiresAgentAttachments` + 「员工管理」组去组级 admin（四个既有条目 `admin: true`）+ 「AI 员工直达」条目 + `ROUTE_META`
- [x] W4 `app-sidebar.tsx` / `hive-index-redirect.tsx` 传 `hasAgentAttachments`
- [x] W5 新页面 `routes/agent-quick-access-page.tsx`（五态、三条直达链接新标签打开 + 复制、移动端 44px、无溢出）+ router 路由
- [x] W6 前端测试：nav-items、app-sidebar/app-shell、hive-index、agent-quick-access-page（五态 + 链接 + target/rel + 复制按钮）、typecheck

## V. 验证与提交

- [x] V1 服务端全量测试（独立测试库 `hive_lane_a_*`；结束时 DROP 并确认无残留）
- [x] V2 `gofmt -l .`、`go vet ./...`、`go build ./...`、`spec check`、`spec lint-cli`、`cli gen --check`、`cli go test ./...`
- [x] V3 Web：`pnpm --filter @fde2e-hive/web test`、`pnpm -r typecheck`、`pnpm audit:contrast`
- [x] V4 中文 conventional commits + trailer `🤖jixoai/fde2e-hive@loch48⌨️`；push 分支并开 PR（不合并）

## R. 独立复核修复（PR #70 review）

- [x] R1 页面 403/错误态可达：`useAgentQuickAccessNav`（`["agent-quick-access","nav"]` 静默、focus 不重查）与页面 `useAgentQuickAccess`（`["agent-quick-access","page"]` 响亮不吞错）拆分 queryKey；挂靠/账户创建 mutation 按前缀失效；集成测试覆盖「侧栏先缓存 403/500 后页面仍显示权限不足/错误态」
- [x] R2 迁移 0061：Up 以 `INSERT ... RETURNING` 临时表仅给本次插入行写迁移审计；Down 按 `migration:0061` 审计的 attachmentId 精确删除迁移行并吊销其令牌，手工 NULL 行保留；测试覆盖预置 NULL-creator 手工行、迁移令牌吊销与 re-Up
- [x] R3 contact-hub：重载查询带 `realm/actor_kind/status` 过滤，查不到明确报错不回落非 agent 账号；`ensureDefaultAttachment` 事务内 `FOR UPDATE` 校验 internal/agent/active；测试覆盖同名 human 账号不被接管/挂靠
- [x] R4 `GET /api/agent-quick-access` 单条挂靠在列表读取后/锁时过期仅跳过该行（不再整单 404）；OpenAPI Errors 补 400/409；测试覆盖一条过期仍 200 返回其余
- [x] R5 细节：nav 版 `refetchOnWindowFocus:false`；`hive-index-redirect` pending 返回 null 不闪空态；`useAdminCreateAccount` 成功失效 quick-access；推导单测前缀独立断言；spec 去掉 token/exchange 依赖；DTO 时间 `.UTC()`
