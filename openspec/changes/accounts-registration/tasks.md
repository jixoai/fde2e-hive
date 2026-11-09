# Tasks: accounts-registration

> 工作流：COMPACT-WORKFLOW + RemixCode（子代理推进、子代理交叉复核；本项目禁用 Codex）。
> UI 一律 shadcn 官方 registry 一手件（禁手写、禁社区件）；两端操作一律走 `apps/api` 薄封装契约
> （引擎原生端点不公网）。一切产出走 openspec 验收。

## T1 · 骨架与迁移（后端先行）

- [ ] **T1.1 工作区骨架**：根 `pnpm-workspace.yaml`、`apps/api`（Node 24+TS+hono）、
  `apps/web`（Vite+React+TW4+shadcn base-nova 初始骨架）、`docker-compose.dev.yml`
  （PG 隔离端口，如 15432 宿主口）。
  - 验收：`docker compose -f docker-compose.dev.yml up -d db` + 两端 dev 命令可起；TS 0 错。
- [ ] **T1.2 better-auth 接入与迁移固化**：锁定 `better-auth@1.7.18`（无 `^`）；实例化
  （username＋admin 插件、`additionalFields`、自定义 {哈希}）；`auth generate` 产出 →
  逐行审读 → 固化为 `db/migrations/0001_ba_core.sql`（含插件列）。
  - 验收：空库一次迁移成功；重跑幂等；`\d` 核对核心表/插件列/唯一索引齐全。
- [ ] **T1.3 域表迁移**：`db/migrations/0002_domain.sql`（design §2.3：invites/
  invite_redemptions/account_capabilities/auth_events/settings）。
  - 验收：迁移链 0001→0002 干净；settings 初值正确。
- [ ] **T1.4 bootstrap admin**：CLI 种子首个 admin（交互或一次性环境变量；幂等）。
  - 验收：迁移后执行即可登录管理面；重复执行幂等。
- [ ] **T1.5 依赖治理**：better-auth/全部依赖锁版本；README dev 节记录升级与
  advisory 巡检纪律（常设项）。
  - 验收：package.json 无浮动版本；README 含巡检说明。

## T2 · 认证域核心

- [ ] **T2.1 username 规则与保留字**：`^[a-z0-9]{3,30}$`＋黑名单接入引擎 validator；
  lower 归一；`immutableUsername`。
  - 验收：单测覆盖：合法/非法/保留字/大小写归一/边界长度/不可改。
- [ ] **T2.2 薄封装骨架**：`/api/auth/*` 只暴露 §4 契约路由；中间件装配次序
  （Origin→限流→会话→强改密门）；引擎原生端点不挂公网（负例断言）。
  - 验收：`GET /api/auth/sign-up/email` 等原生路径 404/405；契约路径可用。
- [ ] **T2.3 审计与限流基座**：`writeAuthEvent`（databaseHooks＋封装落点）＋内存滑动窗口
  限流（登录/注册/可用性预检三档）。
  - 验收：各流程测试断言 auth_events 落行；限流触发 `login.rate_limited`。

## T3 · 三种注册模式（API+UI）

- [ ] **T3.1 开放注册**：`/api/auth/register/open`（策略门＋合成占位邮箱＋会话建立）
  ＋ `/register` 页（官方 signup blocks 收编，策略=open 时呈现）。
  - 验收：注册即登录；撞名 409；策略关闭 403；审计 `register.open`。
- [ ] **T3.2 邀请注册**：`/api/auth/register/invite`＋`databaseHooks.user.create.before`
  行锁核销（预占-建号同事务）＋邀请码输入 UI。
  - 验收：有效码成功且 `used_count+1`、redemption 落库、grants 落 capabilities；
    无效/过期/用尽/吊销四态统一文案拒；并发双请求只成功一次（实证）。
- [ ] **T3.3 内部注册**：`POST /api/admin/accounts`（引擎 createUser＋flags）＋管理页
  「开账号」表单；初始密码只展示一次（复制交互）。
  - 验收：建号 `mustChangePassword=true`；响应含一次性初始密码；列表可见新号。

## T4 · 登录 / 会话 / 强改密

- [ ] **T4.1 登录登出**：`/api/auth/login|logout`＋`/login` 页（官方 login blocks；
  失败/限流提示）。
  - 验收：成功转发引擎会话 cookie；失败统一文案且审计；限流触发。
- [ ] **T4.2 强改密门**：中间件只放行 me/logout/password；前端路由守卫。
  - 验收：内部账号首登任意业务接口 403 `E_PASSWORD_CHANGE_REQUIRED`；改密后全通。
- [ ] **T4.3 改密**：`/api/auth/password`（引擎 changePassword＋revokeOtherSessions＋清
  mustChangePassword）＋改密页（Field 族官方件组合）。
  - 验收：旧密码错拒；成功后他端会话全部 401；cookieCache 未启用（配置断言）。
- [ ] **T4.4 初始密码过期**：过期登录拒绝＋审计；管理面「重置初始密码」可用。
  - 验收：TTL 到点登录被拒；重置后重走强改密。

## T5 · 管理台（一步到位档）

- [ ] **T5.1 管理台骨架**：官方 `sidebar-07` 骨架 + `dashboard-01` data-table 模式；
  路由守卫（仅 admin）。亮/暗两态、390/1280 自适应。
- [ ] **T5.2 账户管理**：列表（分页/搜索）＋禁用/解禁（ban/unban）＋重置初始密码。
- [ ] **T5.3 邀请码管理**：创建（maxUses/过期/备注/grants）＋列表＋吊销。
- [ ] **T5.4 功能分配**：capability grant/revoke 列表化；`/api/auth/me` 回声能力清单。
- [ ] **T5.5 注册策略**：`GET/PUT /api/admin/settings/auth`＋管理页开关（open/invite/closed）。
  - 验收（T5）：全部管理动作落审计；admin 之外 403；UI 全为官方件；空态/加载/错误态齐备。

## T6 · 测试与交付

- [ ] **T6.1 集成测试矩阵**：对真 PG（docker）跑全流程（三模式＋强改密＋邀请并发＋限流＋
  策略切换＋原生端点不暴露负例）；`vitest`。
  - 验收：全绿；关键路径含负例（越权/重放/过期）。
- [ ] **T6.2 前端测试与截图**：组件/单测绿；各页面各状态截图（注册三态/登录/强改密/
  管理台四页；390/1280、亮/暗）落 `.agents/reports/hive/accounts-registration/shots/`。
  - 验收：`typecheck`＋`build` 0 错；截图齐全可复核。
- [ ] **T6.3 E2E 主链**：Playwright 全链（迁移→bootstrap→注册三模式→强改密→管理台操作），
  trace+截图产物。
  - 验收：确定性全绿；与隔离后端同数据；零碰生产端口。
- [ ] **T6.4 HTML 报告**：`steps.json → report.html`（统一生成器，禁手写 HTML），
  落 `.agents/reports/hive/accounts-registration/`；公网曝光交付链接。
  - 验收：结论/数字→逐步截图→before/after（新项目=各状态成对）；索引入主仓
  `.agents/docs/E2E-REPORTS.md`。
- [ ] **T6.5 对抗复核**：reviewer/vision 子代理交叉复核（安全面重点：策略绕过/越权/
  邀请并发/会话吊销）→ 逐条修复 → 复跑。
  - 验收：复核问题全闭或如实登记（含评分）。
- [ ] **T6.6 规格同步与归档**：spec 合入 `openspec/specs/accounts/`；归档本 change；
  子仓提交推送＋主仓指针。
  - 验收：`openspec validate --strict` 通过；README dev 节完整（起法/迁移/bootstrap/测试）。

## 常设项（不归档即生效）

- [ ] **依赖巡检**：better-auth 及其安全 advisories 月度巡检；升级走显式迁移（记录在 README）。

## 非目标提醒（防蔓延）

- 邮箱/手机/第三方实装、SSO、auth.worker 抽取、子账号域名流程、部署上线 hive.fde2e.com、
  计费——均不在本 change（见 proposal Non-Goals）。better-auth 原生端点不公网；OAuth/SSO
  插件面一期禁用。
