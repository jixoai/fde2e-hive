-- 0036_aliyun_ram.sql — Hive 阿里云 RAM 账户管理 + 短信通道绑定（change feat-hive-aliyun-ram）
--
-- 后台统一保存阿里云 RAM 账户凭据（AccessKeyId/AccessKeySecret 以 AES-256-GCM
-- 密文落库，AAD 绑定账户 id 与用途，接口只回掩码），短信通道不再自存 AccessKey，
-- 改为绑定一个已登记的 RAM 账户；region/endpoint 随 RAM 账户走。
--
-- Alpha 阶段零兼容：旧通道 secrets_sealed/region 字段直接移除；生产 0 通道，
-- 清空旧行后加 NOT NULL ram_account_id。

-- +goose Up

CREATE TABLE aliyun_ram_accounts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL UNIQUE CHECK (char_length(name) BETWEEN 1 AND 64),
  description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  access_key_id_masked text NOT NULL DEFAULT '',
  -- AES-256-GCM 密文；AAD 分别为 aliyun-ram/<id>/access-key-id 与
  -- aliyun-ram/<id>/access-key-secret，禁止明文列。
  access_key_id_sealed bytea,
  access_key_secret_sealed bytea,
  region text NOT NULL DEFAULT 'cn-hangzhou' CHECK (char_length(region) <= 64),
  endpoint text NOT NULL DEFAULT '' CHECK (char_length(endpoint) <= 512),
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  last_checked_at timestamptz,
  last_check_ok boolean,
  created_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX aliyun_ram_accounts_status_idx ON aliyun_ram_accounts (status);

ALTER TABLE sms_channels DROP COLUMN IF EXISTS secrets_sealed;
ALTER TABLE sms_channels DROP COLUMN IF EXISTS region;
DELETE FROM sms_channels;
ALTER TABLE sms_channels ADD COLUMN ram_account_id uuid NOT NULL REFERENCES aliyun_ram_accounts(id) ON DELETE RESTRICT;
ALTER TABLE sms_channels DROP CONSTRAINT IF EXISTS sms_channels_config_object;
ALTER TABLE sms_channels ADD CONSTRAINT sms_channels_config_object CHECK (jsonb_typeof(config)='object');

-- +goose Down

ALTER TABLE sms_channels DROP COLUMN IF EXISTS ram_account_id;
ALTER TABLE sms_channels ADD COLUMN region text NOT NULL DEFAULT 'cn-hangzhou';
ALTER TABLE sms_channels ADD COLUMN secrets_sealed bytea;
DROP TABLE IF EXISTS aliyun_ram_accounts;
-- 说明：Down 仅用于本地 reset，数据不恢复。
