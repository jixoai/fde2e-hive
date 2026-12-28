-- 0032_magpie_service.sql — Hive Magpie 服务管理（change hive-magpie-service）
--
-- 归属：Hive 独立 Magpie 控制面：
--   * magpie_services：Magpie 实例（base_url + 加密存储的 web_key）；一个实例可设为默认，
--     chat 首次登录绑定用户专属 key 时使用默认实例（fde2e.aiweb.xin）。
--   * magpie_groups：用户分组（普通组 / VIP 组 / SVIP 组），保存默认网关 cost 上限（分）与
--     并发；修改并发时经 Magpie Web API 批量更新该分组下所有用户 key 的 maxConcurrency。
--   * magpie_user_keys：登录者专属 Magpie gateway key（secret 加密存储），记录分组与
--     当前网关 cost 上限（balance_cents，充值即调高该 cost 上限）。
--
-- 边界：不存任何 key 明文；审计不记录 secret；balance_cents 是 Magpie 网关 cost 上限
-- 的计量配置（不是产品定价）。

-- +goose Up

CREATE TABLE magpie_services (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  slug           text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9_-]{1,31}$'),
  name           text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  base_url       text NOT NULL UNIQUE CHECK (char_length(base_url) BETWEEN 8 AND 512),
  web_key_sealed bytea NOT NULL,
  enabled        boolean NOT NULL DEFAULT true,
  is_default     boolean NOT NULL DEFAULT false,
  created_by     uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX magpie_services_default_uq ON magpie_services (is_default) WHERE is_default;

CREATE TABLE magpie_groups (
  key            text PRIMARY KEY CHECK (key ~ '^[a-z][a-z0-9_-]{1,31}$'),
  name           text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 32),
  default_balance_cents integer NOT NULL DEFAULT 0 CHECK (default_balance_cents BETWEEN 0 AND 100000000),
  concurrency    integer NOT NULL DEFAULT 4 CHECK (concurrency BETWEEN 1 AND 1000),
  sort_order     integer NOT NULL DEFAULT 0,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now()
);

INSERT INTO magpie_groups (key, name, default_balance_cents, concurrency, sort_order) VALUES
  ('normal', '普通组', 0, 4, 0),
  ('vip', 'VIP 组', 1000, 6, 1),
  ('svip', 'SVIP 组', 10000, 10, 2)
ON CONFLICT (key) DO NOTHING;

CREATE TABLE magpie_user_keys (
  account_id              uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  service_id              uuid NOT NULL REFERENCES magpie_services(id) ON DELETE RESTRICT,
  magpie_key_id           text NOT NULL,
  magpie_key_name         text NOT NULL CHECK (char_length(magpie_key_name) BETWEEN 1 AND 120),
  magpie_key_masked       text NOT NULL DEFAULT '',
  magpie_key_secret_sealed bytea NOT NULL,
  group_key               text NOT NULL REFERENCES magpie_groups(key) ON UPDATE CASCADE ON DELETE RESTRICT,
  balance_cents           integer NOT NULL DEFAULT 0 CHECK (balance_cents BETWEEN 0 AND 100000000),
  created_at              timestamptz NOT NULL DEFAULT now(),
  updated_at              timestamptz NOT NULL DEFAULT now(),
  UNIQUE (service_id, magpie_key_id)
);

CREATE INDEX magpie_user_keys_service_idx ON magpie_user_keys (service_id);
CREATE INDEX magpie_user_keys_group_idx ON magpie_user_keys (group_key);

-- Chat 登录会话：chat.fde2e.com 使用独立的本地令牌（Bearer）登录 Hive 账号，
-- 仅可用 `/api/chat/*` 接口；令牌哈希入库，明文只在登录响应出现一次。
CREATE TABLE chat_sessions (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  token_hash   text NOT NULL CHECK (token_hash ~ '^[0-9a-f]{64}$'),
  account_id   uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  ip           inet,
  user_agent   text,
  expires_at   timestamptz NOT NULL,
  revoked_at   timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX chat_sessions_token_hash_uq ON chat_sessions (token_hash);
CREATE INDEX chat_sessions_account_idx ON chat_sessions (account_id, expires_at DESC);
CREATE INDEX chat_sessions_expiry_idx ON chat_sessions (expires_at) WHERE revoked_at IS NULL;

-- +goose Down

DROP TABLE IF EXISTS chat_sessions;
DROP TABLE IF EXISTS magpie_user_keys;
DROP TABLE IF EXISTS magpie_groups;
DROP TABLE IF EXISTS magpie_services;
