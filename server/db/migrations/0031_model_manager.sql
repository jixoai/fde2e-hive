-- 0031_model_manager.sql — 独立模型管理（change hive-model-manager）
--
-- 归属：FDE2E Hive 模型控制面（app 无关，schema 对齐 Keel v2 模型文档）。
--   * model_profiles：账号级 shared 模型配置档与绑定单设备的 device 私有副本；
--     config 为 Keel 归一模型文档（schemaVersion=2 / providers / models / routes），
--     secrets_sealed 为 credentials 的 AES-256-GCM 密文（AAD 绑定 profile id）。
--   * model_devices：账号 × 设备绑定、当前选档、last_seen（在线窗口 60s）、
--     设备凭据 secret_hash = sha256(deviceSecret)（零兼容：注册必填）。
--   * model_account_states：账号级 revision，供设备长轮询 / WS 通知判断变更。
--
-- 边界：不存凭据明文；审计只记录 profile/device 元数据，不记录 config 或凭据。

-- +goose Up

CREATE TABLE model_profiles (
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
  CONSTRAINT model_profiles_scope_device CHECK ((scope = 'device') = (device_id IS NOT NULL)),
  CONSTRAINT model_profiles_device_id_shape CHECK (
    device_id IS NULL OR (char_length(device_id) BETWEEN 8 AND 128 AND device_id ~ '^[A-Za-z0-9._:-]+$')
  ),
  CONSTRAINT model_profiles_config_object CHECK (jsonb_typeof(config) = 'object')
);

CREATE INDEX model_profiles_account_created_idx ON model_profiles (account_id, created_at DESC, id DESC);
CREATE INDEX model_profiles_account_device_idx ON model_profiles (account_id, device_id) WHERE device_id IS NOT NULL;

CREATE TABLE model_devices (
  account_id        uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  device_id         text NOT NULL CHECK (
    char_length(device_id) BETWEEN 8 AND 128 AND device_id ~ '^[A-Za-z0-9._:-]+$'
  ),
  name              text NOT NULL DEFAULT '' CHECK (char_length(name) <= 64),
  platform          text NOT NULL DEFAULT '' CHECK (char_length(platform) <= 32),
  app_version       text NOT NULL DEFAULT '' CHECK (char_length(app_version) <= 64),
  secret_hash       text NOT NULL CHECK (secret_hash ~ '^[a-f0-9]{64}$'),
  active_profile_id uuid REFERENCES model_profiles(id) ON DELETE SET NULL,
  last_seen_at      timestamptz,
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (account_id, device_id)
);

CREATE INDEX model_devices_account_idx ON model_devices (account_id, updated_at DESC, device_id);
CREATE INDEX model_devices_active_profile_idx ON model_devices (active_profile_id)
  WHERE active_profile_id IS NOT NULL;

CREATE TABLE model_account_states (
  account_id uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  revision   bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down

DROP TABLE IF EXISTS model_account_states;
DROP TABLE IF EXISTS model_devices;
DROP TABLE IF EXISTS model_profiles;
