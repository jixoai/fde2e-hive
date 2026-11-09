# Change: accounts-registration

## Why

Owner 2026-11-09 指令：hive（总后台，`hive.fde2e.com`）需要提供**三种注册方式**——
开放注册（任何人可注册；账号密码为基础，邮箱/手机/第三方认证按需实现、前期从简，
但**数据库必须一次设计完整**）、邀请注册（凭邀请码注册）、内部注册（不开放，内部直开账号，
首登强制修改初始密码）；同日另令：**开工前全面调查可复用的活跃/成熟开源库，调查完直接全面推进；
UI 一步到位、可用可上线**。

本 change 是 hive 首个生产功能（此前本仓只有 stateless-loop spike）。三路开源复用调查
（`.agents/reports/hive/oss-survey-{auth,platform,internal}.md`，不入库）结论已并入
本 change design：**认证引擎＝better-auth@1.7.18（MIT，嵌入式，锁补丁版本）＋ Hive 自建域表**；
平台栈＝Hono + zod + pg + 编号 SQL + React/Vite/TW4 + shadcn 官方件（base-nova）；
UI 用 shadcn 官方 blocks（signup/login/dashboard/sidebar）一步到位。

## What Changes

- **hive 生产代码骨架（首次）**：`apps/api`（Node 24 + TS + Hono + better-auth + PostgreSQL）
  ＋ `apps/web`（Vite + React 19 + TW4 + shadcn base-nova 官方件）＋ `db/migrations`
  （编号 SQL：0001 引擎核心表固化 + 0002 Hive 域表）＋ 开发档 compose（PG 隔离端口）。
- **认证引擎复用（锁 `better-auth@1.7.18`，无 `^`）**：username 插件（归一/自定义校验器/
  不可改）、admin 插件（开号/封禁/重置密码/吊销会话）、内建 PG（Kysely）适配器、
  `auth generate` SQL 固化为编号迁移；`user.additionalFields` 承载
  `kind/parentAccountId/createdVia/createdBy/mustChangePassword/initialPasswordExpiresAt`；
  邮箱/手机/微信/第三方/2FA/passkey/机器令牌全部为后续**插件级 additive**（不上破坏性迁移）。
- **Hive 域表（自建）**：`invites` / `invite_redemptions` / `account_capabilities`（能力旗标，
  无价格字段）/ `auth_events`（审计）/ `settings`（注册策略等）。
- **三种注册模式**：开放（username+password＋合成占位邮箱 `<username>@users.hive.internal`）；
  邀请（邀请码事务级核销＋防重放＋可选预置功能分配）；内部（管理员代开＋一次性初始密码
  72h＋**首登强改密硬门**）。
- **登录/会话**：薄封装契约（引擎原生端点**不公网**，防绕过策略门）；会话 30d 绝对＋7d 滑动；
  禁 cookieCache（保吊销即时）；限流（Hono 层）；auth_events 全事件审计；改密全吊销他端会话。
- **管理台（一步到位档）**：账户列表/禁用解禁/重置初始密码、邀请码创建吊销、功能分配、
  注册策略开关；官方 `sidebar-07`＋`dashboard-01` data-table 模式，亮/暗、390/1280、全状态。
- **UI（一步到位档）**：`/register`（官方 signup blocks）、`/login`（官方 login blocks）、
  强制改密页、账户中心——全官方 registry 一手件、零手写。

## Impact

- 仅 `fde2e-hive-v0`（本仓首次生产代码）。不改其他仓、不改任何线上服务。
- 新依赖：PostgreSQL（开发档 docker compose）；better-auth 及平台栈版本清单见 design §6
  （全部锁版本；better-auth 附 advisory 巡检常设项）。
- 用户名为总后台域名体系（`*.site.fde2e.com` 的 `<service>-<username>`）的取值来源，
  本 change 落地的 username 规则即为该体系的准入约束（site.worker 后续 change 消费）。

## Non-Goals

- 邮箱/手机验证与第三方认证的**实装**（引擎插件级 additive 落点已明确；一期仅账号密码）；
  better-auth OAuth/SSO 插件面一期**禁用**。
- 不公网暴露 better-auth 原生 HTTP 端点（只走本 change 的薄封装契约）。
- 跨 worker SSO 与 `auth.worker` 抽取（`auth/` 模块边界保持独立，抽取另立）。
- 子账号开通域名流程（site.worker 对接）、功能分配的产品化界面（本期 schema＋最小 grant API）。
- 部署上线 `hive.fde2e.com`（另立 deployment change；本 change 以本地/预览形态验收）。
- 计费/套餐/价格（永不入 schema；计量在转发路径另立）。
- 找回密码（无邮件/短信通道；管理员重置即路径）。
