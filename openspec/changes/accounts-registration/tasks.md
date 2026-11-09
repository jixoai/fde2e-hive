# Tasks: accounts-registration

> 工作流：COMPACT-WORKFLOW + RemixCode（子代理推进、子代理交叉复核；本项目禁用 Codex）。
> UI 一律 shadcn/ui 官方 registry 一手件（禁手写）；一切产出走 openspec 验收。

## T1 · 骨架与迁移

- [ ] **T1.1 应用骨架**：`apps/api`（Node22+TS+Hono）、`apps/web`（Vite+React+TW4+shadcn
  base 系收编件）、根 `pnpm-workspace.yaml`、`docker-compose.dev.yml`（postgres）。
  - 验收：`docker compose -f docker-compose.dev.yml up -d db` + 两个 dev 命令可起；
    web 空白页 200；TS 0 错。
- [ ] **T1.2 迁移 0001**：`db/migrations/0001_accounts.sql`（design §2 全量表）＋ runner
  （`pnpm db:migrate`，记录 `schema_migrations`）。
  - 验收：空库一次迁移成功；重跑幂等；`\d` 核对 Unique/CHECK 索引齐全。
- [ ] **T1.3 bootstrap admin**：CLI 种子首个 admin（用户名+密码或一次性环境变量）。
  - 验收：迁移后执行即可登录管理面；重复执行幂等（已存在则跳过）。

## T2 · 认证域核心

- [ ] **T2.1 username 规则与保留字**：`^[a-z0-9]{3,30}$`＋黑名单常量＋小写归一。
  - 验收：单测覆盖：合法/非法/保留字/大小写归一/边界长度。
- [ ] **T2.2 密码与会话原语**：argon2id、令牌生成/哈希、cookie 封装。
  - 验收：单测：hash/verify、令牌不可逆、cookie 属性断言。
- [ ] **T2.3 审计基座**：`writeAuthEvent` 封装＋事件类型常量。
  - 验收：各流程测试断言 auth_events 落行。

## T3 · 三种注册模式（API+UI）

- [ ] **T3.1 开放注册**：`/api/auth/register/open`＋`/register` 页（策略=open 时呈现）。
  - 验收：注册即登录；撞名 409；策略关闭时 403；审计 `register.open`。
- [ ] **T3.2 邀请注册**：`/api/auth/register/invite`＋邀请码输入 UI。
  - 验收：有效码成功且 `used_count+1`、redemption 落库、grants 落 capabilities；
    无效/过期/用尽/吊销四态拒；并发双请求只成功一次（行锁+唯一索引实证）。
- [ ] **T3.3 内部注册**：`POST /api/admin/accounts`＋管理页「开账号」表单；
  初始密码只展示一次（含复制交互）。
  - 验收：建号 `must_change=true`；响应含一次性初始密码；列表可见新号。

## T4 · 登录 / 会话 / 强改密

- [ ] **T4.1 登录登出**：`/api/auth/login|logout`＋`/login` 页（含失败提示、限流提示）。
  - 验收：成功建会话（cookie 断言）；失败统一文案且审计 `login.fail`；限流触发
    `login.rate_limited`。
- [ ] **T4.2 强改密门**：must_change 会话只放行 me/logout/password；前端路由守卫。
  - 验收：内部账号首登任意业务接口 403 `E_PASSWORD_CHANGE_REQUIRED`；改密后全通。
- [ ] **T4.3 改密**：`/api/auth/password`＋改密页；成功后吊销他端会话。
  - 验收：旧密码错拒；成功后 `must_change=false`、`initial_expires_at=NULL`、
    其他会话全部 401。
- [ ] **T4.4 初始密码过期**：过期登录拒绝＋审计；管理面「重置初始密码」可用。
  - 验收：TTL 到点登录被拒；重置后重走强改密。

## T5 · 管理面最小集

- [ ] **T5.1 账户管理**：列表（分页/筛选）＋暂停/解禁＋重置初始密码。
- [ ] **T5.2 邀请码管理**：创建（maxUses/过期/备注/grants）＋列表＋吊销。
- [ ] **T5.3 功能分配**：capability grant/revoke 列表化；`/api/auth/me` 回声能力清单。
- [ ] **T5.4 注册策略**：`GET/PUT /api/admin/settings/auth`＋管理页开关（open/invite/closed）。
  - 验收（T5）：全部管理动作落审计；admin 之外 403；UI 为 shadcn 官方件。

## T6 · 测试与交付

- [ ] **T6.1 集成测试**：对真 PG（docker）跑全流程矩阵（三模式＋强改密＋邀请并发＋
  限流＋策略切换）；`node --test`。
  - 验收：全绿；关键路径含负例（越权/重放/过期）。
- [ ] **T6.2 E2E 报告**：真实页面截图（注册三态/登录/强改密/管理面）→ HTML 报告
  （`scripts/e2e-report-gen.mjs` 同族；落主仓 `.agents/reports/hive/accounts-registration/`）；
  索引进 `.agents/docs/E2E-REPORTS.md`。
  - 验收：报告入库、步骤 PASS/FAIL 如实。
- [ ] **T6.3 子代理交叉复核**（reviewer/vision 组合）→ 修复 → 复跑。
  - 验收：复核问题全闭或如实登记。
- [ ] **T6.4 规格同步与归档**：spec 合入 `openspec/specs/accounts/`；归档本 change；
  子仓提交推送＋主仓指针。
  - 验收：`openspec validate --strict` 通过；README dev 节更新（起法/迁移/bootstrap）。

## 非目标提醒（防蔓延）

- 邮箱/手机/第三方认证实装、SSO、auth.worker 抽取、子账号域名流程、部署上线——
  均不在本 change（见 proposal Non-Goals）。
