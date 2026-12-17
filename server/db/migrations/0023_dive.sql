-- 0023_dive.sql — Dive 远程配置同步（change dive-remote-config）
--
-- 归属：FDE2E Dive（语音＋屏幕桌面 Agent）商业层。Hive 承载：
--   * dive_profiles：账号级 shared 配置档与绑定单设备的 device 私有副本；
--     secrets_sealed 为 api_keys 的 AES-256-GCM 密文（AAD 绑定 profile id），
--     非敏感配置在 config jsonb。
--   * dive_devices：账号 × 设备绑定、当前选档、last_seen（在线窗口 60s）。
--   * dive_account_states：账号级 revision，供设备长轮询判断是否有变更。
--
-- 边界：不存 provider key 明文；审计只记录 profile/device 元数据，不记录 config。

-- +goose Up

CREATE TABLE dive_profiles (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id     uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name           text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  description    text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  scope          text NOT NULL CHECK (scope IN ('shared', 'device')),
  device_id      text,
  config         jsonb NOT NULL DEFAULT '{}'::jsonb,
  secrets_sealed bytea,
  version        integer NOT NULL DEFAULT 1 CHECK (version >= 1),
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT dive_profiles_scope_device CHECK ((scope = 'device') = (device_id IS NOT NULL)),
  CONSTRAINT dive_profiles_device_id_shape CHECK (
    device_id IS NULL OR (char_length(device_id) BETWEEN 8 AND 128 AND device_id ~ '^[A-Za-z0-9._:-]+$')
  ),
  CONSTRAINT dive_profiles_config_object CHECK (jsonb_typeof(config) = 'object')
);

CREATE INDEX dive_profiles_account_created_idx ON dive_profiles (account_id, created_at DESC, id DESC);
CREATE INDEX dive_profiles_account_device_idx ON dive_profiles (account_id, device_id) WHERE device_id IS NOT NULL;

CREATE TABLE dive_devices (
  account_id        uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  device_id         text NOT NULL CHECK (
    char_length(device_id) BETWEEN 8 AND 128 AND device_id ~ '^[A-Za-z0-9._:-]+$'
  ),
  name              text NOT NULL DEFAULT '' CHECK (char_length(name) <= 64),
  platform          text NOT NULL DEFAULT '' CHECK (char_length(platform) <= 32),
  app_version       text NOT NULL DEFAULT '' CHECK (char_length(app_version) <= 64),
  active_profile_id uuid REFERENCES dive_profiles(id) ON DELETE SET NULL,
  last_seen_at      timestamptz,
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (account_id, device_id)
);

CREATE INDEX dive_devices_account_idx ON dive_devices (account_id, updated_at DESC, device_id);
CREATE INDEX dive_devices_active_profile_idx ON dive_devices (active_profile_id)
  WHERE active_profile_id IS NOT NULL;

CREATE TABLE dive_account_states (
  account_id uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  revision   bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down

DROP TABLE IF EXISTS dive_account_states;
DROP TABLE IF EXISTS dive_devices;
DROP TABLE IF EXISTS dive_profiles;
