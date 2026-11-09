# Design: accounts-registration

## 1. 身份模型决策（先定语义，再谈实现）

### 1.1 username ＝ 域名体系主键（与 site.worker 同源）

总后台的 username 是后续 `*.site.fde2e.com` 域名分配（`<service>-<username>`）的取值来源，
因此准入规则直接采用 DNS 标签约束：

- 形态：`^[a-z0-9]{3,30}$`（连续、无特殊符号；输入一律小写归一，存储小写）。
- 唯一性：大小写不敏感（`lower(username)` 唯一索引）；长度 30 上限保证
  `webrtc-<username>` 等前缀拼接后仍是合法 DNS 标签（≤63）。
- 保留字黑名单（代码常量维护，不进 DB）：`auth / site / tunnel / webrtc / report /
  worker / www / api / admin / root / system / hive / support / mail / smtp / ns / dns /
  cdn / static / …`。site.worker 立项时以本清单为上游单源。

### 1.2 注册模式＝策略 × 事实

- **策略**（可变、管理员可改）：`settings['auth.registration_mode']` ∈ `open | invite | closed`，
  默认 `open`（开发期方便）；fde2e 正式上线时改一行配置即可切 `invite`。
- **事实**（不可变、落库可审计）：`accounts.created_via` ∈ `open | invite | internal`；
  邀请另落 `invite_redemptions`。任何统计/审计只信事实，不信策略。

### 1.3 账号类型与子账号

- `accounts.kind` ∈ `personal | sub`，`parent_account_id` 自引用。
  子账号＝「功能与域名的容器」（Owner 口径「开子账号，本质上是给子账号提供域名服务」），
  本期只建 schema ＋ 允许管理员建号，**登录/域名流程留后续 change**（不阻塞）。
- 平台角色：`accounts.role` ∈ `user | admin`。`admin` 仅用于总后台管理面；
  首个 admin 由 CLI bootstrap 种子（`pnpm bootstrap:admin --username … --password …`，
  或读取一次性环境变量），不设默认口令。

### 1.4 内部账号「首登强改密」

- 管理员代开 → 系统生成 16 字符高熵初始密码（**只展示一次**，不落日志）→
  `account_passwords.must_change = true`，`initial_expires_at = now() + 72h`（可配）。
- 用户登录成功后进入**强改密门**：会话仍建立，但除
  `GET /api/auth/me`、`POST /api/auth/logout`、`POST /api/auth/password` 之外的所有
  业务接口一律 `403 E_PASSWORD_CHANGE_REQUIRED`；改密成功即解锁。
- 初始密码过期后登录直接拒绝（提示联系管理员重置）；管理员可「重置初始密码」重新走该流程。

### 1.5 一期简化面（明确从简，schema 兜底）

- 仅实现账号密码；不要求邮箱/手机，不做验证，不接第三方。表已建、字段已留。
- 「找回密码」不做（无通道）；管理员重置即路径。
- 邮箱唯一性策略已按**全库唯一**建索引（未验证也占位，防抢注混乱）；未来若改「仅验证后
  唯一」属于收紧约束的迁移，风险可控。

## 2. 数据库 schema（0001 一次性建齐；PG 14+）

```sql
-- 0001_accounts.sql

CREATE TABLE accounts (
  id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  username          text NOT NULL,                                    -- ^[a-z0-9]{3,30}$
  display_name      text,
  kind              text NOT NULL DEFAULT 'personal' CHECK (kind IN ('personal','sub')),
  parent_account_id uuid REFERENCES accounts(id),                     -- 子账号（域名/配额容器）
  role              text NOT NULL DEFAULT 'user' CHECK (role IN ('user','admin')),
  status            text NOT NULL DEFAULT 'active'
                    CHECK (status IN ('active','suspended','deleted')),
  created_via       text NOT NULL CHECK (created_via IN ('open','invite','internal')),
  created_by        uuid REFERENCES accounts(id),                     -- internal 开号者
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now(),
  suspended_at      timestamptz,
  deleted_at        timestamptz,
  CHECK (kind <> 'sub' OR parent_account_id IS NOT NULL)
);
CREATE UNIQUE INDEX accounts_username_uq ON accounts (lower(username));
CREATE INDEX accounts_parent_idx ON accounts (parent_account_id) WHERE parent_account_id IS NOT NULL;

CREATE TABLE account_passwords (
  account_id         uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  password_hash      text NOT NULL,                 -- argon2id
  must_change        boolean NOT NULL DEFAULT false,
  initial_expires_at timestamptz,                   -- 内部初始密码有效期（默认 72h）
  changed_at         timestamptz NOT NULL DEFAULT now(),
  created_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE account_emails (                        -- 一期不启用（仅 schema）
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  email       text NOT NULL,
  verified_at timestamptz,
  is_primary  boolean NOT NULL DEFAULT false,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX account_emails_uq ON account_emails (lower(email));
CREATE UNIQUE INDEX account_emails_primary_uq ON account_emails (account_id) WHERE is_primary;

CREATE TABLE account_phones (                        -- 一期不启用（仅 schema）
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  phone       text NOT NULL,                        -- E.164
  verified_at timestamptz,
  is_primary  boolean NOT NULL DEFAULT false,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX account_phones_uq ON account_phones (phone);
CREATE UNIQUE INDEX account_phones_primary_uq ON account_phones (account_id) WHERE is_primary;

CREATE TABLE account_identities (                    -- 第三方登录（provider 无关）
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id       uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  provider         text NOT NULL,                   -- google / github / wechat / apple / …
  provider_user_id text NOT NULL,
  profile          jsonb NOT NULL DEFAULT '{}',
  linked_at        timestamptz NOT NULL DEFAULT now(),
  last_login_at    timestamptz
);
CREATE UNIQUE INDEX account_identities_uq ON account_identities (provider, provider_user_id);

CREATE TABLE sessions (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id   uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  token_hash   text NOT NULL UNIQUE,                -- sha256(高熵令牌)
  created_at   timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  last_seen_at timestamptz,
  user_agent   text,
  ip           inet,
  revoked_at   timestamptz
);
CREATE INDEX sessions_account_idx ON sessions (account_id) WHERE revoked_at IS NULL;

CREATE TABLE api_tokens (                            -- worker 互认 / CLI（预留，本期不暴露）
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id   uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name         text NOT NULL,
  token_hash   text NOT NULL UNIQUE,
  scopes       text[] NOT NULL DEFAULT '{}',
  created_at   timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz,
  last_used_at timestamptz,
  revoked_at   timestamptz
);

CREATE TABLE invites (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code       text NOT NULL UNIQUE,                  -- 高熵随机串
  created_by uuid REFERENCES accounts(id),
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
  account_id  uuid NOT NULL REFERENCES accounts(id),
  redeemed_at timestamptz NOT NULL DEFAULT now(),
  ip          inet
);
CREATE UNIQUE INDEX invite_redemptions_uq ON invite_redemptions (invite_id, account_id);

CREATE TABLE account_capabilities (                  -- 功能分配；价格永不入 schema
  account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  capability text NOT NULL,
  source     text NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','invite','plan')),
  granted_by uuid REFERENCES accounts(id),
  granted_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz,
  PRIMARY KEY (account_id, capability)
);

CREATE TABLE auth_events (                           -- 认证域审计（append-only）
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  account_id uuid REFERENCES accounts(id),
  type       text NOT NULL,
  ip         inet,
  user_agent text,
  meta       jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX auth_events_type_time_idx ON auth_events (type, created_at DESC);
CREATE INDEX auth_events_account_idx ON auth_events (account_id, created_at DESC);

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
`account.suspend` / `account.unlock` / `account.create` / `capability.grant` /
`capability.revoke` / `settings.update`。

## 3. 流程与事务边界

### 3.1 开放注册

`POST /api/auth/register/open {username,password,displayName?}`
→ 校验策略（`registration_mode==='open'`，否则 403）→ username 规则＋保留字校验 →
`INSERT accounts(created_via='open')` + `account_passwords(must_change=false)` + 建会话
（同事务）→ 审计 `register.open` → 返回登录态。用户名唯一冲突返回 `409 E_USERNAME_TAKEN`。

### 3.2 邀请注册

`POST /api/auth/register/invite {inviteCode,username,password,displayName?}`
→ 事务内 `SELECT … FOR UPDATE` 锁 invites 行 → 校验：存在 / `revoked_at IS NULL` /
未过期 / `used_count < max_uses`（否则分别 `E_INVITE_INVALID / E_INVITE_EXPIRED /
E_INVITE_EXHAUSTED`，对外统一文案「邀请码无效或不可用」以防枚举）→ 建号
（`created_via='invite'`）＋插 `invite_redemptions` ＋ `used_count+1` ＋ 写入
`grants` 到 `account_capabilities(source='invite')` ＋建会话，全部同事务提交。
重放（并发双击）由行锁＋唯一索引双保险拒掉。

### 3.3 内部注册（管理面）

`POST /api/admin/accounts {username,displayName?,password?}`（admin 会话）
→ 建号（`created_via='internal'`, `created_by=操作者`）＋ `must_change=true` ＋
`initial_expires_at=now()+72h` → 若未指定密码则系统生成 16 字符 base58 → **明文密码只随
响应返回一次**（同时落审计 meta 不含明文）→ 管理员线下告知用户 → 用户首登 → 强改密门。

### 3.4 登录 / 强改密门 / 改密

- `POST /api/auth/login {username,password}`：限流（按 IP＋按用户名双桶）→ 验证
  （统一失败文案「用户名或密码错误」＋审计 `login.fail`）→ 检查 `status='active'` →
  检查初始密码有效期（过期拒）→ 建会话（cookie `hive_session`，30 天滑动）→
  返回 `{mustChangePassword}`。
- 强改密门＝鉴权中间件级：`must_change=true` 的会话只放行 me/logout/password。
- `POST /api/auth/password {oldPassword,newPassword}`：校验旧密码（内部场景＝初始密码）→
  更新 hash、`must_change=false`、`initial_expires_at=NULL`、`changed_at=now()` →
  **吊销该账号其他所有会话**（保留当前）→ 审计 `password.change`。

### 3.5 会话

- 令牌＝32 字节随机（base64url），cookie 只存令牌本体，库内只存 `sha256`。
- cookie 属性：`httpOnly; SameSite=Lax; Path=/; Secure`（非本地 http 强制）；
  30 天绝对过期＋7 天滑动续期（`last_seen_at` 更新）。
- 登录/注册成功后轮换会话（防会话固定）。

## 4. API 面（一期全集）

公共：`GET /api/auth/registration-policy`（供 UI 渲染）、`POST /api/auth/register/open`、
`POST /api/auth/register/invite`、`POST /api/auth/login`、`POST /api/auth/logout`、
`GET /api/auth/me`（账户信息＋capabilities＋mustChangePassword）、
`POST /api/auth/password`。
管理（admin 会话）：`POST/GET /api/admin/accounts`、
`POST /api/admin/accounts/:id/suspend|unlock|reset-initial-password`、
`POST/GET /api/admin/invites`、`POST /api/admin/invites/:id/revoke`、
`POST/DELETE /api/admin/accounts/:id/capabilities`、
`GET/PUT /api/admin/settings/auth`。

错误约定：HTTP 状态码 + `{ code, message }`；`code` 机器可读（`E_*`），`message` 中文人话。

## 5. 安全基线（一期最小集）

- 密码哈希 argon2id（`@node-rs/argon2` 预编译件）；密码长度 10–128，不强制复杂度。
- CSRF：SameSite=Lax ＋ 非 GET 请求 Origin/Referer 校验（回环/同源放行，跨源 403）。
- 限流：内存滑动窗口（登录 10 次/15 分钟/IP＋5 次/15 分钟/用户名；注册 5 次/小时/IP）。
  单实例够用；多实例化时替换为共享存储（记入 Non-Goals 演进）。
- 审计：上表全事件；`invite.create` 记录 grants；密码明文绝不入日志/审计。
- 错误不泄露账号存在性：登录失败统一文案；注册撞名例外（开放注册场景需要明确反馈）。

## 6. 技术选型（可否决）

| 件 | 选型 | 理由 |
|---|---|---|
| 运行时 | Node 22 + TypeScript（`--experimental-strip-types` 直跑，沿本仓 spike 风格） | 仓库既有约定；零构建链 |
| HTTP | Hono（node-server 适配） | 轻、路由/中间件干净、可迁移（CF Workers/celld 语义） |
| DB | PostgreSQL 14+；`pg` 官方驱动；编号 SQL migrations + 小 runner（无 ORM） | schema 见上；迁移可读可审，与 mgmt/keel 大方向一致 |
| 校验 | zod | 输入校验与类型复用；体量小 |
| Web | Vite + React + TW4 + shadcn/ui 官方 registry 一手件（base 系样式） | 主仓纪律：组件禁手写 |

开发：`docker compose up -d db` + `pnpm db:migrate` + `pnpm --filter api dev` +
`pnpm --filter web dev`。

## 7. 目录与模块边界（为 auth.worker 抽取预留）

```
apps/api/src/
  auth/        ← 本 change 全部认证域代码（注册/登录/会话/密码/管理面）
  db/          ← 连接与迁移 runner
  http/        ← 路由装配、中间件（origin、限流、会话、强改密门）
  index.ts
apps/web/src/  ← /register /login /change-password /admin（最小）
db/migrations/ ← 0001_accounts.sql …
```

`auth/` 只依赖 `db/`，不依赖任何产品面；未来抽到 `auth.worker` 时整体平移＋暴露
service-to-service 面（audience 化令牌）——本次不实现，仅保持边界。

## 8. 决策记录（拍板项，可否决）

1. username `^[a-z0-9]{3,30}$`、小写归一、`lower()` 唯一；保留字黑名单代码维护。
2. 注册策略默认 `open`（开发/预览期）；正式上线切 `invite` 属配置操作。
3. 内部账号：系统生成初始密码（16 字符）＋72h 有效＋首登强改密硬门；管理员亦可用
   「重置初始密码」重走流程（一期不做自助找回）。
4. 邀请码默认单次（`max_uses` 可设）、可过期、可吊销；`grants` 预置功能分配随核销落库。
5. 密码口令：argon2id、10–128；登录统一失败文案；会话吊销策略＝改密全吊销。
6. 一期不实装任何邮箱/手机/第三方验证与 OAuth 流程（schema/表就绪，接口形状预留）。
7. 技术选型见 §6；`role` 用 `user|admin` 两值，首个 admin 走 CLI bootstrap。
8. 邮箱唯一索引＝全库唯一（未验证也占位）；如后续改「仅验证唯一」按收紧迁移处理。
