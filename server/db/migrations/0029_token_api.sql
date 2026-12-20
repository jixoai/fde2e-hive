-- 0029_token_api.sql — Token API 应用服务（change token-api-service）
--
-- 归属：FDE2E Hive "Token API" 应用服务。承载：
--   * token_api_templates：账号级配置模板；body 为 JSON 文本（含 {{param}} 占位符），
--     params 为服务端识别出的参数字段元数据数组。
--   * token_api_codes：授权码；仅存 sha256(code) 与 AES-256-GCM 密文明文；
--     默认最多绑定 3 台设备（max_devices），可后台修改；绑定模板并以
--     params（非敏感）+ secrets_sealed（敏感参数，AES-256-GCM）保存应用值。
--   * token_api_devices：授权码下的设备席位（deviceId、名称/平台/版本、
--     sha256(deviceSecret)、last_seen_at）。
--
-- 边界：不存授权码明文与设备 secret 明文；审计只记元数据。

-- +goose Up

CREATE TABLE token_api_templates (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  body        text NOT NULL CHECK (char_length(body) BETWEEN 2 AND 65536),
  params      jsonb NOT NULL DEFAULT '[]'::jsonb,
  version     integer NOT NULL DEFAULT 1 CHECK (version >= 1),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT token_api_templates_params_array CHECK (jsonb_typeof(params) = 'array')
);

CREATE INDEX token_api_templates_account_idx
  ON token_api_templates (account_id, created_at DESC, id DESC);

CREATE TABLE token_api_codes (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id     uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name           text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  code_hash      text NOT NULL UNIQUE CHECK (code_hash ~ '^[a-f0-9]{64}$'),
  code_sealed    bytea NOT NULL,
  status         text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
  max_devices    integer NOT NULL DEFAULT 3 CHECK (max_devices BETWEEN 1 AND 100),
  template_id    uuid REFERENCES token_api_templates(id) ON DELETE RESTRICT,
  params         jsonb NOT NULL DEFAULT '{}'::jsonb,
  secrets_sealed bytea,
  applied_at     timestamptz,
  revoked_at     timestamptz,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT token_api_codes_params_object CHECK (jsonb_typeof(params) = 'object')
);

CREATE INDEX token_api_codes_account_idx
  ON token_api_codes (account_id, created_at DESC, id DESC);
CREATE INDEX token_api_codes_template_idx
  ON token_api_codes (template_id) WHERE template_id IS NOT NULL;

CREATE TABLE token_api_devices (
  code_id      uuid NOT NULL REFERENCES token_api_codes(id) ON DELETE CASCADE,
  device_id    text NOT NULL CHECK (
    char_length(device_id) BETWEEN 8 AND 128 AND device_id ~ '^[A-Za-z0-9._:-]+$'
  ),
  name         text NOT NULL DEFAULT '' CHECK (char_length(name) <= 64),
  platform     text NOT NULL DEFAULT '' CHECK (char_length(platform) <= 32),
  app_version  text NOT NULL DEFAULT '' CHECK (char_length(app_version) <= 64),
  secret_hash  text NOT NULL CHECK (secret_hash ~ '^[a-f0-9]{64}$'),
  last_seen_at timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (code_id, device_id)
);

CREATE INDEX token_api_devices_code_idx
  ON token_api_devices (code_id, created_at ASC, device_id);

-- +goose Down

DROP TABLE IF EXISTS token_api_devices;
DROP TABLE IF EXISTS token_api_codes;
DROP TABLE IF EXISTS token_api_templates;
