-- 0004_webrtc_worker.sql — WebRTC 二期控制面（webrtc-worker-service）
-- 归属：自建；价格永不入 schema（配额只做计数，价格在合同/套餐层）；时间一律 timestamptz。
-- 与账户表无外键：account_id/sub 为跨服务不透明标识（hive user.id），保持服务解耦。

CREATE TABLE usage_quotas (                    -- 每账号（含子账号）配额与封禁态
  account_id       text PRIMARY KEY,
  concurrent_limit integer NOT NULL DEFAULT 8 CHECK (concurrent_limit >= 0),
  daily_limit      integer NOT NULL DEFAULT 200 CHECK (daily_limit >= 0),
  banned_at        timestamptz,
  ban_reason       text,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE turn_credentials (                -- 签发事实（只存 username/时间，不存密码）
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id text NOT NULL,
  sub        text NOT NULL,
  username   text NOT NULL,
  expires_at timestamptz NOT NULL,
  issued_at  timestamptz NOT NULL DEFAULT now(),
  issued_by  text NOT NULL,                    -- 调用方 service id
  via        text NOT NULL DEFAULT 'api',      -- api | ice
  ip         inet
);
CREATE INDEX turn_credentials_account_active_idx ON turn_credentials (account_id, expires_at DESC);
CREATE INDEX turn_credentials_account_issued_idx ON turn_credentials (account_id, issued_at DESC);
CREATE INDEX turn_credentials_expires_idx ON turn_credentials (expires_at);

CREATE TABLE webrtc_events (                   -- 审计 + 用量观测（append-only）
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  type       text NOT NULL,
  account_id text,
  service    text,
  ip         inet,
  meta       jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webrtc_events_type_time_idx ON webrtc_events (type, created_at DESC);
CREATE INDEX webrtc_events_account_time_idx ON webrtc_events (account_id, created_at DESC);
