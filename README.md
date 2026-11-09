# fde2e-hive — FDE2E Hive（企业 SaaS 中枢）

> FDE2E Hive＝产品宇宙「公司」层：企业 SaaS 平台设施，将所有产品、智能体、人类串联起来的
> 中枢平台；内置智能体，负责沉淀企业知识、对 AI 员工持续升级。**商业化主战场。**
> 名册唯一信源：主仓 `jixoai/fde2e` → `.agents/docs/PRODUCT-UNIVERSE.md`。
> 状态：**骨架仓**（Owner 2026-11-04 指令 bootstrap；功能开发等正式立项 change）。
> 一切任务走 openspec change；工作流 = COMPACT-WORKFLOW + RemixCode（详见本仓 AGENTS.md）。

## 产品定位（Owner 口述 2026-11-04）

- **串联中枢**：把六个职能 Agent（Omni/Echo/Lens/Meta/Void/Moon）、四件手（CU/BU/AU/VU）、
  工位（Browser）与人类组织成一家能运转的企业。
- **知识沉淀与持续升级**：内置智能体负责沉淀企业知识，对 AI 员工持续升级。
- **B 端采购与转发枢纽**：帮企业做各种云服务的购买，服务请求经 Hive 转发、针对性配置——
  **计量点必须内建于转发路径**（每次转发即一条计量事件）。
- **终局底座**：AI 员工评估定级、信用平台、有组织的群体员工服务的组织与数据底座（远期）。

## 与 fde2e-mgmt 的关系（Owner 裁决 2026-11-04）

mgmt 从未经过正式验收 → **重起本仓新骨架**，重做组织架构；新骨架立住后再从 mgmt 迁移。
mgmt 是**迁移来源与参考实现**（其工单/提案/知识/台账/审批语义、双部署理念、ADR-001~004
值得研读），**不是本仓代码基座**——禁止直接继承 mgmt 代码。

## 域名

未分配。立项时按主仓 `.agents/docs/PORT.md` 认领（HTTP 服务域名免登记，走
`pnpm tunnel:expose`；对外候选 `hive.fde2e.com`，未定稿前不上）。

## 开发（dev）

> 变更规格：`openspec/changes/accounts-registration/`（design.md 为准）。
> 认证引擎 = better-auth（锁精确版本 1.7.18，无 `^`）＋ Hive 自建域表；核心表 SQL
> 由引擎生成后**人工审读固化**进编号迁移（`db/migrations/0001_ba_core.sql`）。

### 环境要求

- Node ≥ 24（当前基线 Node 24 LTS；本机验证于 v26；原生 type stripping，无 tsx/构建步骤）
- pnpm（缺失时 `corepack enable`；npm 源不稳可加 `--registry=https://registry.npmmirror.com`）
- Docker（PG 开发档）或本机 PostgreSQL 14+

### 端口约定（避开主仓隧道段 13600-13799 与 13689/13690/13691/13696/13697）

| 服务 | 端口 | 说明 |
|---|---|---|
| PostgreSQL（compose） | 127.0.0.1:15432 | 库 `hive`；测试库 `hive_test`（测试自动建库） |
| apps/api | 127.0.0.1:15433 | 配置经 `apps/api/.env`（复制 `.env.example`） |
| apps/web（Vite） | 15434 | `/api` 代理到 15433 |

### 起法

```bash
pnpm install
docker compose -f docker-compose.dev.yml up -d db     # PG（仅宿主回环 15432）
cp apps/api/.env.example apps/api/.env               # 填 DATABASE_URL 与 BETTER_AUTH_SECRET
pnpm db:migrate                                      # 编号 SQL 迁移（幂等，可重跑）
pnpm bootstrap:admin                                 # 首个 admin（环境变量或 TTY 交互；幂等）
pnpm dev:api                                         # http://127.0.0.1:15433
pnpm dev:web                                         # http://localhost:15434
```

### 测试

```bash
pnpm typecheck        # apps/api + apps/web 均 0 错
pnpm test             # 集成测试矩阵（对真 PG：自动建 hive_test + 迁移）
```

集成测试覆盖：三模式注册（开放/邀请/内部）＋ 邀请四态拒用与并发双击 ＋ 强改密门全放行路径
＋ 改密吊销他端会话 ＋ 初始密码过期/重置 ＋ 登录限流（IP/用户名两档）＋ 策略切换
（open/invite/closed）＋ 引擎原生端点不暴露负例 ＋ 越权/未登录负例。

### 前端 UI 纪律（shadcn 官方一手件）

- `apps/web` 已就位 shadcn **base-nova** 官方底座：`components.json`（style=base-nova）+
  主题变量（一手取自官方 registry：`/init?base=base&style=nova` 与 `/r/styles/base-nova/index.json`）
  + 自托管字体 `@fontsource-variable/geist`（非 CDN）。页面/组件由 Wave 2 收编官方 blocks。
- 新增件一律 `pnpm dlx shadcn@latest add <block|component>`；**若 CLI 取数通道报
  `other side closed`**（本机 2026-11-09 实录），按项目纪律以
  `curl https://ui.shadcn.com/r/styles/base-nova/<item>.json` 取回 registry JSON 落位（同为一手源）。
- 语义色令牌（`bg-background`/`text-muted-foreground` 等），禁硬编码色与非语义色底；图标用 lucide 单色。

### 目录

```
apps/api/src/auth/   引擎实例（插件/钩子）+ 薄封装路由 + 强改密门 + 限流 + 审计 + 用户名规则
apps/api/src/db/     连接池与迁移 runner（schema_migrations，逐文件单事务）
apps/api/src/domain/ Hive 域表访问（invites/redemptions/capabilities/auth_events/settings）
apps/api/src/http/   路由装配与中间件（Origin → 限流 → 会话 → 强改密门）
db/migrations/       编号 SQL：0001 引擎核心表（生成固化）＋ 0002 Hive 域表
```

### 依赖升级与安全巡检纪律（常设）

- **better-auth 锁精确补丁版本**（`"better-auth": "1.7.18"`，无 `^`），且 `@better-auth/core`
  必须与其同版本；升级 = 显式动作：读官方 upgrade 指南 → 重跑
  `pnpm dlx @better-auth/cli generate --config scripts/auth-cli.config.ts` → 逐行审读产出 →
  新增编号迁移（禁止运行时自动 migrate / 禁止直接改 0001）→ 回归 `pnpm test`。
- **月度巡检 better-auth 安全公告**（GitHub security advisories）：一期已禁用 OAuth/SSO
  插件面（advisory 集中区）；`session.cookieCache` 永久关闭（缓存会使吊销延迟）。
- 其余依赖同样锁版本；批量升级后必须过 `pnpm typecheck` + `pnpm test` 全绿再提交。

