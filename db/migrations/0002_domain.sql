-- 0002_domain.sql — Hive 域表（design §2.3 逐字落地）
-- 归属：自建（引擎核心表见 0001_ba_core.sql）；价格永不入 schema（计量在转发路径另立）。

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
