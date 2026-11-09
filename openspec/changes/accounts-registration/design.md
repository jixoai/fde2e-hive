# Design: accounts-registration

## 0. 选型结论（开源复用调查 · 2026-11-09）

三路调查报告（不入库，本地）：`.agents/reports/hive/oss-survey-auth.md` / `oss-survey-platform.md` / `oss-survey-internal.md`。

- **认证引擎＝better-auth（MIT，嵌入式库，v1.7.18，锁精确补丁版本）**。它是唯一 TS 嵌入式候选
  （零新增容器/镜像，国内自托管最友好），与 Hono 官方集成；username 插件（归一＋自定义校验器＋
  不可改）、admin 插件（开号/封禁/重置密码/吊销会话）、内建 PG（Kysely）适配器、`auth generate`
  产出 SQL 可并入编号迁移链、`additionalFields` 承载域语义；邮箱/手机/**微信**/第三方/passkey/
  2FA/api-key 后续全部插件级 additive。**不走「原语自建」**（会话库赛道已被 better-auth 收敛，
  自建＝把全部认证安全面背上身）；**不 fork**（用插件/钩子/域表取得自主性）。
- **平台栈**：hono 4.13.17 / @hono/node-server 2.1.6 / @hono/zod-validator 0.9.1 / zod 4.6.7 /
  pg 8.23.1 / @node-rs/argon2 2.2.2 / 编号 SQL 迁移（小 runner）/ React 19.3 + Vite 8.3 + TW4
  4.3 + shadcn CLI 4.23（**base-nova 官方默认族**）+ RHF 7.91 + @hookform/resolvers 7.0 +
  TanStack Query 5.107 / Table 9.3 / recharts 3.10 / date-fns 4.4 / lucide-react 1.70 /
  react-router 8.5 / vitest 5.1 / Playwright 1.65。**Node 24 LTS 基线、TS 7**。开发/测试一律
  PostgreSQL 14+。
- **UI 一步到位（可用可上线档）**：注册＝官方 `signup-0X` blocks、登录＝`login-0X` blocks、
  强改密/账户设置＝官方 Field 族（Set/Group/Label/Error）组合、管理台＝`sidebar-07` 骨架 +
  `dashboard-01` 的 data-table 模式——全部 shadcn **官方 registry 一手件**，零手写、零社区件。

## 1. 身份模型决策

### 1.1 username ＝ 域名体系主键（与 site.worker 同源）

总后台的 username 是后续 `*.site.fde2e.com` 域名分配（`<service>-<username>`）的取值来源，
因此准入规则直接采用 DNS 标签约束：

- 形态：`^[a-z0-9]{3,30}$`（连续、无特殊符号；输入一律小写归一，存储小写）。
- 唯一性：大小写不敏感（引擎 username 插件 `toLowerCase` 归一 + unique）。
- 保留字黑名单（代码常量维护，接入引擎 `usernameValidator`）：`auth / site / tunnel /
  webrtc / report / worker / www / api / admin / root / system / hive / support / mail /
  smtp / ns / dns / cdn / static / …`。site.worker 立项时以本清单为上游单源。
- `immutableUsername: true`（username 不可改，域名体系安定）。

### 1.2 注册模式＝策略 × 事实

- **策略**（可变、管理员可改）：`settings['auth.registration_mode']` ∈ `open | invite | closed`，
  默认 `open`（开发期方便）；fde2e 正式上线时改一行配置即可切 `invite`。
- **事实**（不可变、落库可审计）：`user.createdVia` ∈ `open | invite | internal`；
  邀请另落 `invite_redemptions`。统计/审计只信事实，不信策略。

### 1.3 账号类型与子账号 / 角色

- `user.additionalFields`：`kind`（`personal | sub`，默认 personal）、`parentAccountId`
  （子账号容器）；子账号本期建列＋允许管理员建号，登录/域名流程留后续 change。
- 角色：引擎 admin 插件承载（`role: user | admin`，`defaultRole: 'user'`）；
  「暂停/解禁」映射引擎 `banUser/unbanUser`（连带 banned/banReason/banExpires 列）；
  「重置初始密码」映射 `setUserPassword` + 我们置 `mustChangePassword=true`。
- 首个 admin 由 CLI bootstrap（`pnpm bootstrap:admin`，一次性环境变量或交互输入；重复执行幂等）。

### 1.4 内部账号「首登强改密」

- 管理员代开 → 系统生成 16 字符高熵初始密码（**只展示一次**，不落日志）→
  `user.mustChangePassword = true`、`initialPasswordExpiresAt = now() + 72h`（可配）。
- 用户登录成功后进入**强改密门**（Hono 中间件）：会话仍建立，但除
  `GET /api/auth/me`、`POST /api/auth/logout`、`POST /api/auth/password` 之外的所有业务接口
  一律 `403 E_PASSWORD_CHANGE_REQUIRED`；改密成功即解锁。
- 初始密码过期后登录直接拒绝（提示联系管理员重置）；管理员可「重置初始密码」重走流程。

### 1.5 一期简化面（明确从简，schema 兜底）

- 仅实现账号密码；不做邮箱/手机验证、不接第三方。
- 引擎 sign-up 的 email 为必填 → 一期合成**占位邮箱** `<username>@users.hive.internal`
  （`.internal` 特殊用途 TLD、不可投递、不验证）；将来启用真邮箱走 `changeEmail` 补齐，
  「真邮箱权威归属（引擎 user.email vs 扩展表）」届时定；**本期不建多值邮箱/手机/身份表**
  （引擎单值模型 + phone-number/social 插件为 additive 落点；若确需多值，以 additive 表补齐）。
- 「找回密码」不做（无通道）；管理员重置即路径。

## 2. 数据库 schema（归属划分一次到位）

### 2.1 归属划分

| 层 | 表/列 | 归属与纪律 |
|---|---|---|
| 引擎核心表 | `user` / `session` / `account` / `verification`（含 username/admin 插件列） | **better-auth 拥有**；`auth generate` 产出 SQL → 逐行审读后固化为 `0001_ba_core.sql`；引擎升级按官方 upgrade 指南 + 新迁移文件，**禁止运行时自动 migrate** |
| 扩展列 | `user.kind / parentAccountId / createdVia / createdBy / mustChangePassword / initialPasswordExpiresAt` | 通过 `additionalFields`（`input:false`，全部服务端写入） |
| Hive 域表 | `invites` / `invite_redemptions` / `account_capabilities` / `auth_events` / `settings` | **自建**（DDL 见 §2.3），`0002_domain.sql` |

原设计 12 表映射：`accounts`→引擎 user＋扩展列；`account_passwords`→引擎 account（凭证）；
`sessions`→引擎 session；`account_emails/phones/identities`→一期不建（见 §1.5）；
`api_tokens`→后续（引擎 api-key/bearer/jwt 插件）。

**「schema 一次设计完整」的兑现方式**：核心表＋域表一次建齐；全部后续认证方式
（邮箱/手机/微信/第三方/2FA/passkey/机器令牌）都有引擎插件级 **additive** 落点——不产生破坏性迁移。

### 2.2 引擎生成 SQL 的固化纪律

- `npx auth generate` 产出 → 人工审读（表名/列/索引/插件列齐全）→ 固化为编号迁移，随本仓演进。
- 锁 better-auth 精确补丁版本（`"better-auth": "1.7.18"`，不加 `^`）；升级＝显式动作
  （跑 upgrade 指南、补迁移、回归）；跟踪 GitHub security advisories（采用前提）。

### 2.3 Hive 域表 DDL（`0002_domain.sql`）

```sql
CREATE TABLE invites (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code       text NOT NULL UNIQUE,                  -- 高熵随机串
  created_by text,                                  -- 操作者 user.id
  note       text,
  max_uses   integer NOT NULL DEFAULT 1 CHECK (max_uses >= 1),
  used_count integer NOT NULL DEFAULT 0 CHECK (used_count >= 0),
  grants     jsonb NOT NULL DEFAULT '[]',           -- 预置功能分配（capability 数组）
  expires_at timestamptz,
  revoked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (used_count <= max_uses)
);

CREATE TABLE invite_redemptions (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  invite_id   uuid NOT NULL REFERENCES invites(id),
  user_id     text NOT NULL,
  redeemed_at timestamptz NOT NULL DEFAULT now(),
  ip          inet
);
CREATE UNIQUE INDEX invite_redemptions_uq ON invite_redemptions (invite_id, user_id);

CREATE TABLE account_capabilities (                  -- 功能分配；价格永不入 schema
  user_id    text NOT NULL,
  capability text NOT NULL,
  source     text NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','invite','plan')),
  granted_by text,
  granted_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz,
  PRIMARY KEY (user_id, capability)
);

CREATE TABLE auth_events (                           -- 认证域审计（append-only）
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id    text,
  type       text NOT NULL,
  ip         inet,
  user_agent text,
  meta       jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX auth_events_type_time_idx ON auth_events (type, created_at DESC);
CREATE INDEX auth_events_user_idx ON auth_events (user_id, created_at DESC);

CREATE TABLE settings (
  key        text PRIMARY KEY,
  value      jsonb NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO settings (key, value) VALUES
  ('auth.registration_mode',       '"open"'),        -- open | invite | closed
  ('auth.initial_password_ttl_hours', '72');
```

审计事件类型（一期全集）：`register.open` / `register.invite` / `register.internal` /
`login.ok` / `login.fail` / `login.rate_limited` / `logout` / `password.change` /
`password.reset` / `invite.create` / `invite.revoke` / `invite.redeem` /
`account.ban` / `account.unban` / `account.create` / `capability.grant` /
`capability.revoke` / `settings.update` / `authz.denied` / `invite.reject`。
（`register.internal` 与 `account.create` 同点发射；`authz.denied` 带 `meta.reason`（如 `banned`）；
`invite.reject` 覆盖四态拒绝（not_found/revoked/expired/exhausted）同事件＋`meta.reason`，不落明文码。）

## 3. 流程与事务边界（引擎落点）

### 3.1 开放注册

`POST /api/auth/register/open {username,password,displayName?}` → 薄封装校验策略
（`registration_mode==='open'`，否则 403）→ username 规则（引擎 validator 兜底）→
`auth.api.signUpEmail({ email: '<username>@users.hive.internal', username, password, name })`
→ 域写入（createdVia='open'）→ 审计 `register.open` → 建立会话（引擎签发，转发 Set-Cookie）。
撞名返回 `409 E_USERNAME_TAKEN`（username-available 预检可选接口另供前端）。

### 3.2 邀请注册

`POST /api/auth/register/invite {inviteCode,username,password,displayName?}` → 事务要点：
核销放引擎 `databaseHooks.user.create.before`（同库/同连接池）——`SELECT … FOR UPDATE` 锁
invites 行 → 校验：存在 / `revoked_at IS NULL` / 未过期 / `used_count < max_uses`
（对外统一文案「邀请码无效或不可用」以防枚举）→ 预占（`used_count+1`）→ 建号（引擎事务）
→ 核销收尾事务（核销行＋`grants` 落 `account_capabilities(source='invite')`＋审计
`invite.redeem`）。**任一步收尾失败 MUST 撤销刚建账号（级联会话）并返回 5xx**——注册对用户
呈现 all-or-nothing；残余窗口仅「核销已提交而响应未达」（不产生未核销账号）。并发双击由
行锁＋redemptions 唯一索引双保险。补偿 MUST 单事务完成（删核销/能力孤儿行＋回滚
`used_count`＋删账号）；连续补偿失败 MUST 自动封禁该账号并大声留痕。begin 阶段异常分类：
四态拒绝＝400 `E_INVITE_INVALID`，基础设施异常（锁超时/池耗尽）＝503 `E_UNAVAILABLE`
（引擎会吞非 `APIError` 形态的钩子错误——实现 MUST 以 `APIError` 子类透传）。

### 3.3 内部注册（管理面）

`POST /api/admin/accounts {username,displayName?,password?}`（admin 会话）→
引擎 admin `createUser`（email 合成占位）→ 置 `mustChangePassword=true`、
`initialPasswordExpiresAt=now()+72h`、`createdVia='internal'`、`createdBy=操作者` →
未指定密码则系统生成 16 字符 base58 → **明文只随响应返回一次**（审计不含明文）。

### 3.4 登录 / 强改密门 / 改密

- `POST /api/auth/login {username,password}`：限流（§5）→ `auth.api.signInUsername`
  （username 含控制字符→400 `E_VALIDATION`，先落 `login.fail(reason=malformed)`）→
  统一失败文案「用户名或密码错误」＋审计 `login.fail` → 检查 banned → 检查初始密码有效期
  （过期拒）→ 转发会话 cookie → 返回 `{mustChangePassword, account}`。
- 强改密门＝Hono 中间件：`mustChangePassword` 会话只放行 me/logout/password。
- `POST /api/auth/password {oldPassword,newPassword}`：`auth.api.changePassword` →
  置 `mustChangePassword=false`、`initialPasswordExpiresAt=null` → `revokeOtherSessions`
  （改密全吊销他端）→ 审计 `password.change`。

### 3.5 会话

- 引擎模型：`expiresIn` 30 天绝对 + `updateAge` 7 天滑动；cookie `httpOnly; SameSite=Lax;
  Path=/; Secure`（非本地 http 强制）。
- **禁止启用 `cookieCache`**：官方 advisory（GHSA-fvxx-76fc-893x）证实缓存下吊销会延迟，
  与「改密全吊销」规格冲突。
- **会话令牌存储＝引擎模型（不透明令牌本体落库）**：显式决策（§8-6），替代原「只存 sha256」。

### 3.6 对外契约（关键）

- **只暴露薄封装**（§4 路径）：策略门、邀请核销、审计、限流都在我们手里，契约稳定，
  将来换实现/抽 auth.worker 不影响对外面。
- **不公网挂 better-auth 原生 HTTP 端点**（`/api/auth/sign-up/*`、`/api/auth/admin/*` 等一律
  不暴露）——防止绕过注册策略门与审计单点。将来 OAuth 回调确有需要时按路径白名单再挂。
- 服务端 `auth.api.*` 调用不经过引擎内建限流 → 限流按 §5 在 Hono 层自建。

## 4. API 面（一期全集）

公共：`GET /api/auth/registration-policy`、`POST /api/auth/register/open`、
`POST /api/auth/register/invite`、`POST /api/auth/login`、`POST /api/auth/logout`、
`GET /api/auth/me`（账户信息＋capabilities＋mustChangePassword）、
`POST /api/auth/password`、`GET /api/auth/username-available?username=`（注册预检，宽松限流）、
`GET /api/auth/initial-password-ttl`（初始密码有效期回显，供前端提示语；非敏感）。
管理（admin 会话）：`POST/GET /api/admin/accounts`、
`POST /api/admin/accounts/:id/ban|unban|reset-initial-password`、
`POST/GET /api/admin/invites`、`POST /api/admin/invites/:id/revoke`、
`POST/DELETE /api/admin/accounts/:id/capabilities`、`GET/PUT /api/admin/settings/auth`。

错误约定：HTTP 状态码 + `{ code, message }`；`code` 机器可读（`E_*`），`message` 中文人话；
资源/依赖暂不可用＝`E_UNAVAILABLE`（503，带 `Retry-After`）。

## 5. 安全基线（一期最小集）

- 密码哈希＝argon2id（`@node-rs/argon2` 预编译件），经引擎
  `emailAndPassword.password.{hash,verify}` 自定义接回；密码长度 10–128，不强制复杂度。
- CSRF：SameSite=Lax ＋ 非 GET 请求 Origin/Referer 校验（回环/同源放行，跨源 403）。
- 限流：Hono 层内存滑动窗口（登录 10 次/15 分钟/IP＋5 次/15 分钟/用户名；注册 5 次/小时/IP；
  username-available 宽松）。单实例够用；多实例化时替换共享存储。
- IP 信任边界：`TRUST_PROXY`（默认 `false`＝只信 socket 地址，忽略 XFF/X-Real-IP；
  **生产边缘部署 MUST 置 `true`**，且只取 XFF 最后一段（反代追加段），非法值回退 socket）。
- 连接预算与并发闸：单笔建号峰值占 2 条共享池连接；建号并发闸默认 6 且 MUST ≤
  (pool−4)/2（禁止逼近池上限）；共享池 `statement_timeout` 30s（CLI/迁移不受限）；池等待
  超时/瞬时 DB 故障统一映射 503 `E_UNAVAILABLE`＋`Retry-After`（检测 MUST 遍历 `cause` 链
  以穿透引擎包装）；启动时对「池/闸值被夹逼」「`TRUST_PROXY=true` 且非回环 HOST」打显式告警。
- ban 与改密约束：ban/unban 与会话吊销单事务原子，请求层对 `banned` 一律 401＋审计
  `authz.denied(reason=banned)`；改密 MUST 拒绝与当前密码相同的「新」密码。
- 审计：§2.3 全事件；`invite.create` 记录 grants；密码明文绝不入日志/审计。
- 错误不泄露账号存在性：登录失败统一文案；注册撞名例外（开放注册需要明确反馈）。
- **依赖治理（采用 better-auth 的前提）**：锁精确补丁版本；跟踪 GitHub security advisories
  （集中披露时快速升级）；一期禁用 OAuth/SSO 插件面（advisory 集中区）。

## 6. 技术选型（采用清单；版本为 2026-11-09 调查快照，安装时对表最新补丁）

| 库 | 版本 | License | 用途 |
|---|---|---|---|
| better-auth | **1.7.18（锁死，无 `^`）** | MIT | 认证引擎（核心表/会话/插件） |
| hono / @hono/node-server / @hono/zod-validator | 4.13.17 / 2.1.6 / 0.9.1 | MIT | HTTP 框架/Node 适配/校验接线 |
| zod | 4.6.7 | MIT | 输入校验与类型复用 |
| pg | 8.23.1 | MIT | PostgreSQL 驱动（编号 SQL 迁移 + 小 runner） |
| @node-rs/argon2 | 2.2.2 | MIT | 密码哈希（argon2id） |
| react / react-dom / vite / tailwindcss | 19.3.1 / 8.3.7 / 4.3.5 | MIT | Web 前端与构建 |
| shadcn CLI（base-nova 族） | 4.23.0 | MIT | 官方组件唯一来源（含 signup/login/dashboard/sidebar blocks） |
| @base-ui/react | 1.9.0 | MIT | shadcn base-nova 默认底座（随 registry 件带入） |
| react-hook-form / @hookform/resolvers | 7.91.0 / 7.0.5 | MIT | 表单（官方两条路径择 RHF） |
| @tanstack/react-query / react-table | 5.107.1 / 9.3.1 | MIT | 服务端状态/管理台表格 |
| recharts / date-fns / lucide-react / react-router | 3.10.1 / 4.4.0 / 1.70.0 / 8.5.1 | MIT/ISC | 图表/日期/图标/路由 |
| vitest / @playwright/test | 5.1.0 / 1.65.0 | MIT / Apache-2.0 | 单测·集成 / E2E |

否决清单（一句带过，详调查报告）：Fastify/NestJS/Elysia/Adonis（Node-only 或重魔法）、
Drizzle/Prisma（schema 双源/代码生成，违背 SQL 单一信源）、TanStack Form（本期 RHF 生态更密）、
Refine/React-Admin/SAK（第三方组件不合官方一手件纪律）、Payload/Directus（框架耦合/许可）、
@hono/session 0.x、graphile-migrate（停更）。

运行基线：Node 24 LTS（type stripping 默认，免实验旗标）；TS 7；pnpm workspace。
开发：`docker compose -f docker-compose.dev.yml up -d db`（PG 隔离端口）+ api dev + web dev。

## 7. 目录与模块边界（为 auth.worker 抽取预留）

```
apps/api/src/
  auth/        ← better-auth 实例（配置/插件/钩子）＋薄封装路由＋mustChangeGate＋限流＋审计
  db/          ← pg 连接与迁移 runner
  http/        ← 路由装配、中间件（origin、限流、会话、强改密门）
  index.ts
apps/web/src/  ← /register /login /change-password /account /admin（官方 blocks 收编）
db/migrations/ ← 0001_ba_core.sql（引擎生成固化）＋ 0002_domain.sql ＋ …
```

`auth/` 只依赖 `db/` 与引擎，不依赖任何产品面；未来抽到 `auth.worker` 时整体平移＋暴露
service-to-service 面（audience 化令牌）——本次不实现，仅保持边界。

## 8. 决策记录（拍板项，可否决）

1. username `^[a-z0-9]{3,30}$`、小写归一、`lower()` 唯一；保留字黑名单代码维护；
   `immutableUsername`。
2. 注册策略默认 `open`（开发/预览期）；正式上线切 `invite` 属配置操作。
3. 内部账号：系统生成初始密码（16 字符）＋72h 有效＋首登强改密硬门；管理员可重置重走。
4. 邀请码默认单次（`max_uses` 可设）、可过期、可吊销；`grants` 随核销落库。
5. 密码＝argon2id、10–128；登录统一失败文案；改密全吊销他端会话。
6. **会话令牌按引擎模型落库（不透明令牌本体）**：接受（动机：32 字节高熵＋签名 cookie＋
   DB 读写面最小化＋改密全吊销；替代原「只存 sha256」设计），并禁止 cookieCache 保吊销即时。
7. **邮箱一期合成占位** `<username>@users.hive.internal`（不可投递、不验证）；
   真邮箱补齐路径＝`changeEmail`，权威归属届时定。
8. **不公网挂引擎原生端点**；对外只走 §4 薄封装契约（防策略绕过、保审计单点）。
9. 采纳 better-auth@1.7.18（MIT）锁补丁＋advisory 巡检；不 fork。
10. UI 一步到位＝官方 blocks（signup/login/dashboard/sidebar）＋ Field 族组合；全状态、
    390/1280、亮/暗；Node 24 基线。
