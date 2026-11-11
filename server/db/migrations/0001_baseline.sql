-- 0001_baseline.sql — FDE2E Hive Go 服务端全新基线（greenfield）
--
-- 归属：本 change（hive-go-rewrite，D1）。旧 Node 迁移 db/migrations/0001–0006 与
-- better-auth 引擎表**不再进入本库**；生产切换时旧库直接废弃重建（Owner 已授权破坏性更新）。
--
-- 纪律：
--   * 时间列一律 timestamptz（无裸 timestamp）。
--   * 价格永不入 schema（配额只做计数，计价在合同/套餐配置层）。
--   * 所有凭据只存哈希：sessions.token_hash / api_tokens.token_hash / tunnels.token_hash /
--     invites.code_hash 均为 sha256 hex（CHECK 约束把「误存明文」挡在库层）。
--   * 索引按查询形状设计：控制台列表（account + created_at desc）、审计 range/游标
--     （account/type + created_at desc, id desc）、令牌按 account、通道按 account+status、
--     域名 active 部分唯一 + 冷却查询。
--   * updated_at 由应用写入（无触发器），避免隐藏副作用；默认值仅供 INSERT 兜底。
--
-- 版本表：hive_schema_migrations（goose runner 配置，见 internal/db/migrate.go）。

-- +goose Up

-- ---------------------------------------------------------------------------
-- 账号域
-- ---------------------------------------------------------------------------

CREATE TABLE accounts (
  id                           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  username                     text NOT NULL,
  display_name                 text NOT NULL,
  kind                         text NOT NULL DEFAULT 'personal'
                               CHECK (kind IN ('personal', 'sub')),
  parent_id                    uuid REFERENCES accounts(id) ON DELETE RESTRICT,
  role                         text NOT NULL DEFAULT 'user'
                               CHECK (role IN ('user', 'admin')),
  status                       text NOT NULL DEFAULT 'active'
                               CHECK (status IN ('active', 'banned')),
  must_change_password         boolean NOT NULL DEFAULT false,
  initial_password_expires_at  timestamptz,
  created_via                  text NOT NULL
                               CHECK (created_via IN ('open', 'invite', 'internal')),
  created_by                   uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at                   timestamptz NOT NULL DEFAULT now(),
  updated_at                   timestamptz NOT NULL DEFAULT now(),
  -- 用户名规则与域名体系同源：小写归一、3–30 位字母数字、创建后不可改。
  CONSTRAINT accounts_username_format CHECK (username ~ '^[a-z0-9]{3,30}$'),
  CONSTRAINT accounts_display_name_len CHECK (char_length(display_name) BETWEEN 1 AND 64),
  -- 子账号必须有父账号；主账号不得有父账号；子账号不得再嵌套（parent 必须是主账号由应用保证）。
  CONSTRAINT accounts_sub_has_parent CHECK ((kind = 'sub') = (parent_id IS NOT NULL)),
  CONSTRAINT accounts_no_self_parent CHECK (parent_id IS NULL OR parent_id <> id)
);

CREATE UNIQUE INDEX accounts_username_uq ON accounts (username);
-- 控制台账号列表：按创建时间倒序分页（可叠加 kind/status 过滤）。
CREATE INDEX accounts_created_idx ON accounts (created_at DESC);
-- 控制台用户名前缀搜索（LIKE 'abc%' 走 text_pattern_ops）。
CREATE INDEX accounts_username_pattern_idx ON accounts (username text_pattern_ops);
-- 子账号列表 / 上限计数：按父账号。
CREATE INDEX accounts_parent_idx ON accounts (parent_id) WHERE parent_id IS NOT NULL;

CREATE TABLE credentials (
  account_id    uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  provider      text NOT NULL DEFAULT 'password',
  password_hash text NOT NULL,
  -- 初始密码有效期：非空且已过 → 该凭证不可用于登录（应用层判 401 并记审计）。
  expires_at    timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (account_id, provider),
  CONSTRAINT credentials_provider_nonempty CHECK (length(provider) > 0),
  -- PHC 自描述串（$argon2id$v=19$m=...,t=...,p=...$...）。
  CONSTRAINT credentials_phc CHECK (password_hash LIKE '$%$%')
);

CREATE INDEX credentials_expiry_idx ON credentials (expires_at) WHERE expires_at IS NOT NULL;

-- ---------------------------------------------------------------------------
-- 会话 / 个人 API 令牌 / 邀请
-- ---------------------------------------------------------------------------

CREATE TABLE sessions (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  -- 会话令牌只存 sha256 hex；明文只出现在 Set-Cookie。
  token_hash   text NOT NULL CHECK (token_hash ~ '^[0-9a-f]{64}$'),
  account_id   uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  ip           inet,
  user_agent   text,
  expires_at   timestamptz NOT NULL,
  last_seen_at timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX sessions_token_hash_uq ON sessions (token_hash);
-- 会话列表 / 改密后全吊销 / 封禁即时生效（按 account + 到期）。
CREATE INDEX sessions_account_expiry_idx ON sessions (account_id, expires_at DESC);
-- 过期清扫。
CREATE INDEX sessions_expiry_idx ON sessions (expires_at);

CREATE TABLE api_tokens (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id   uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name         text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  -- 可辨识前缀（如 hvt_ab12cd34）；列表只回显它，明文仅创建响应一次。
  prefix       text NOT NULL CHECK (char_length(prefix) BETWEEN 4 AND 32),
  token_hash   text NOT NULL CHECK (token_hash ~ '^[0-9a-f]{64}$'),
  -- 能力作用域（capability slug 快照）；授权不得超过签发账户当前有效能力。
  scopes       text[] NOT NULL DEFAULT '{}' CHECK (cardinality(scopes) >= 1),
  expires_at   timestamptz,
  last_used_at timestamptz,
  revoked_at   timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX api_tokens_token_hash_uq ON api_tokens (token_hash);
-- 控制台令牌列表：按 account + 创建时间倒序。
CREATE INDEX api_tokens_account_created_idx ON api_tokens (account_id, created_at DESC);
-- 过期/吊销清扫（只扫仍可用行）。
CREATE INDEX api_tokens_expiry_idx ON api_tokens (expires_at) WHERE revoked_at IS NULL;

CREATE TABLE invites (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  -- 邀请码只存 sha256 hex；明文仅创建响应一次。
  code_hash   text NOT NULL CHECK (code_hash ~ '^[0-9a-f]{64}$'),
  -- 供列表辨识的尾部提示（如 ****a1b2），非敏感。
  code_hint   text NOT NULL CHECK (char_length(code_hint) BETWEEN 2 AND 16),
  created_by  uuid REFERENCES accounts(id) ON DELETE SET NULL,
  status      text NOT NULL DEFAULT 'active'
              CHECK (status IN ('active', 'revoked')),
  max_uses    integer NOT NULL DEFAULT 1 CHECK (max_uses >= 1),
  used_count  integer NOT NULL DEFAULT 0 CHECK (used_count >= 0 AND used_count <= max_uses),
  -- 邀请预置能力（核销时写入该账户 grants；slug 与 capability_definitions 对齐）。
  grant_slugs text[] NOT NULL DEFAULT '{}',
  expires_at  timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX invites_code_hash_uq ON invites (code_hash);
-- admin 邀请列表：状态筛选 + 创建时间倒序。
CREATE INDEX invites_status_created_idx ON invites (status, created_at DESC);
CREATE INDEX invites_expiry_idx ON invites (expires_at) WHERE status = 'active';

CREATE TABLE invite_redemptions (
  invite_id   uuid NOT NULL REFERENCES invites(id) ON DELETE CASCADE,
  account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  redeemed_at timestamptz NOT NULL DEFAULT now(),
  ip          inet,
  -- 同一邀请对同一账号只允许一次核销（并发重复提交由主键兜底）。
  PRIMARY KEY (invite_id, account_id)
);

CREATE INDEX invite_redemptions_account_idx ON invite_redemptions (account_id, redeemed_at DESC);

-- ---------------------------------------------------------------------------
-- 能力（capability）目录与授予
-- ---------------------------------------------------------------------------

CREATE TABLE capability_definitions (
  slug        text PRIMARY KEY,
  name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  description text NOT NULL DEFAULT '',
  group_key   text NOT NULL DEFAULT 'general',
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  -- 命名空间式 slug：chat.basic / files.read / domains:read 均可。
  CONSTRAINT capability_definitions_slug_format
    CHECK (slug ~ '^[a-z][a-z0-9]*([.:][a-z][a-z0-9_-]*)+$')
);

-- 能力目录分组展示（控制台能力目录按组排列）。
CREATE INDEX capability_definitions_group_idx ON capability_definitions (group_key, slug);

CREATE TABLE capability_grants (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id      uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  capability_slug text NOT NULL REFERENCES capability_definitions(slug) ON DELETE RESTRICT,
  source          text NOT NULL DEFAULT 'manual'
                  CHECK (source IN ('manual', 'invite', 'plan')),
  expires_at      timestamptz,
  granted_by      uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  -- 同一账号同一能力只有一行直接授予（整套替换语义靠它幂等）。
  UNIQUE (account_id, capability_slug)
);

-- 「谁拥有该能力」反查。
CREATE INDEX capability_grants_slug_idx ON capability_grants (capability_slug);
CREATE INDEX capability_grants_expiry_idx ON capability_grants (expires_at)
  WHERE expires_at IS NOT NULL;

-- ---------------------------------------------------------------------------
-- 租户域名 / 内网穿透通道 / TURN 配额
-- ---------------------------------------------------------------------------

CREATE TABLE domains (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id     uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  -- 目标类型：channel（默认转发到该账号同名通道）| upstream（直连 http(s) 地址）。
  kind           text NOT NULL CHECK (kind IN ('channel', 'upstream')),
  service_slug   text NOT NULL CHECK (service_slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
  fqdn           text NOT NULL,
  status         text NOT NULL DEFAULT 'active'
                 CHECK (status IN ('active', 'released')),
  -- 释放时写入 released_at + DOMAIN_COOLDOWN_DAYS；冷却核查只看这一列。
  cooldown_until timestamptz,
  created_at     timestamptz NOT NULL DEFAULT now(),
  released_at    timestamptz,
  released_by    uuid REFERENCES accounts(id) ON DELETE SET NULL,
  CONSTRAINT domains_fqdn_lower CHECK (fqdn = lower(fqdn)),
  CONSTRAINT domains_released_at_matches_status
    CHECK ((status = 'released') = (released_at IS NOT NULL))
);

-- active 集合内 fqdn 全库唯一（并发双申请兜底成 409）。
CREATE UNIQUE INDEX domains_active_fqdn_uq ON domains (fqdn) WHERE status = 'active';
-- 同一账号同一 service 同时只能有一个 active 域名。
CREATE UNIQUE INDEX domains_active_service_uq ON domains (account_id, service_slug)
  WHERE status = 'active';
-- 控制台域名列表：按 account + 创建时间倒序。
CREATE INDEX domains_account_created_idx ON domains (account_id, created_at DESC);
-- 冷却核查：某 fqdn 最近一次释放的冷却截止。
CREATE INDEX domains_fqdn_cooldown_idx ON domains (fqdn, cooldown_until DESC)
  WHERE status = 'released';

CREATE TABLE tunnels (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id   uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name         text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 32),
  subdomain    text NOT NULL CHECK (subdomain ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
  -- 通道令牌只存 sha256 hex；明文仅创建响应一次。
  token_hash   text NOT NULL CHECK (token_hash ~ '^[0-9a-f]{64}$'),
  target_host  text NOT NULL CHECK (char_length(target_host) BETWEEN 1 AND 255),
  target_port  integer NOT NULL CHECK (target_port BETWEEN 1 AND 65535),
  status       text NOT NULL DEFAULT 'active'
               CHECK (status IN ('active', 'revoked', 'expired')),
  expires_at   timestamptz NOT NULL,
  last_seen_at timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now(),
  revoked_at   timestamptz,
  CONSTRAINT tunnels_revoked_at_matches_status
    CHECK ((status = 'revoked') = (revoked_at IS NOT NULL))
);

CREATE UNIQUE INDEX tunnels_token_hash_uq ON tunnels (token_hash);
-- 同一时刻同一子域只能有一个 active 通道。
CREATE UNIQUE INDEX tunnels_active_subdomain_uq ON tunnels (subdomain) WHERE status = 'active';
-- 同一账号同一通道名只能有一个 active 通道。
CREATE UNIQUE INDEX tunnels_active_account_name_uq ON tunnels (account_id, name)
  WHERE status = 'active';
-- 控制台通道列表：按 account + 状态。
CREATE INDEX tunnels_account_status_idx ON tunnels (account_id, status, created_at DESC);
-- 到期清扫。
CREATE INDEX tunnels_expiry_idx ON tunnels (expires_at) WHERE status = 'active';

CREATE TABLE turn_leases (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id   uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  -- daily：日额度桶（quota_window=UTC 日期，used 递增）；
  -- concurrent：单次签发租约（quota_window=凭证 jti，used=1，过期自动出池）。
  kind         text NOT NULL CHECK (kind IN ('daily', 'concurrent')),
  quota_window text NOT NULL CHECK (char_length(quota_window) BETWEEN 1 AND 64),
  used         integer NOT NULL DEFAULT 0 CHECK (used >= 0),
  expires_at   timestamptz NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (account_id, kind, quota_window)
);

CREATE INDEX turn_leases_expiry_idx ON turn_leases (expires_at);

-- ---------------------------------------------------------------------------
-- 审计（append-only；fail-closed 由应用与业务同事务写入保证）
-- ---------------------------------------------------------------------------

CREATE TABLE audit_events (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  -- 事件保留历史：账号被删则置空，不级联删除审计。
  account_id  uuid REFERENCES accounts(id) ON DELETE SET NULL,
  -- 操作者名字快照（账号改名/删除后仍可读）。
  actor_name  text NOT NULL,
  event_type  text NOT NULL CHECK (char_length(event_type) BETWEEN 1 AND 64),
  target_kind text NOT NULL DEFAULT '',
  target_id   text,
  summary     text NOT NULL DEFAULT '',
  ip          inet,
  severity    text NOT NULL DEFAULT 'info'
              CHECK (severity IN ('info', 'warning', 'error', 'critical')),
  -- 敏感白名单脱敏后的结构化补充（禁 cookie/token/password 明文）。
  meta        jsonb NOT NULL DEFAULT '{}',
  created_at  timestamptz NOT NULL DEFAULT now()
);

-- 个人审计流（普通用户只见自己）：account + 时间倒序游标。
CREATE INDEX audit_events_account_time_idx ON audit_events (account_id, created_at DESC, id DESC);
-- 类型筛选（action 过滤）：type + 时间倒序游标。
CREATE INDEX audit_events_type_time_idx ON audit_events (event_type, created_at DESC, id DESC);
-- admin 全站时间倒序游标（无 account/type 过滤）。
CREATE INDEX audit_events_time_idx ON audit_events (created_at DESC, id DESC);

-- ---------------------------------------------------------------------------
-- 系统设置（注册策略 / 初始密码有效期；价格永不在本表）
-- ---------------------------------------------------------------------------

CREATE TABLE settings (
  key        text PRIMARY KEY CHECK (key ~ '^[a-z][a-z0-9_.-]{1,63}$'),
  value      jsonb NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO settings (key, value) VALUES
  ('auth.registration_mode', '"open"'),  -- open | invite | closed
  ('auth.initial_password_ttl_hours', '72');

-- +goose Down
DROP TABLE IF EXISTS settings;
DROP TABLE IF EXISTS audit_events;
DROP TABLE IF EXISTS turn_leases;
DROP TABLE IF EXISTS tunnels;
DROP TABLE IF EXISTS domains;
DROP TABLE IF EXISTS capability_grants;
DROP TABLE IF EXISTS capability_definitions;
DROP TABLE IF EXISTS invite_redemptions;
DROP TABLE IF EXISTS invites;
DROP TABLE IF EXISTS api_tokens;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS credentials;
DROP TABLE IF EXISTS accounts;
