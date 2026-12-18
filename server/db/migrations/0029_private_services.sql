-- +goose Up
-- 设备凭据只存摘要。命令、签名库和制品均在提供方设备。
CREATE TABLE service_devices (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id uuid NOT NULL REFERENCES accounts ON DELETE CASCADE,
  name text NOT NULL CHECK (name ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$'),
  group_name text NOT NULL CHECK (group_name ~ '^[a-z0-9][a-z0-9_-]{0,62}$'),
  secret_hash text NOT NULL UNIQUE CHECK (secret_hash ~ '^[0-9a-f]{64}$'),
  created_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz,
  last_seen_at timestamptz,
  UNIQUE (account_id, group_name, id)
);
CREATE UNIQUE INDEX service_device_name ON service_devices(account_id,group_name,name) WHERE revoked_at IS NULL;

CREATE TABLE private_services (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id uuid NOT NULL,
  group_name text NOT NULL,
  provider_id uuid NOT NULL,
  name text NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9._-]{0,62}$'),
  preset text NOT NULL CHECK (preset IN ('command','android-sign','apple-sign','apple-notarize')),
  allowed_devices text[] NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now(),
  removed_at timestamptz,
  FOREIGN KEY (account_id,group_name,provider_id) REFERENCES service_devices(account_id,group_name,id) ON DELETE CASCADE,
  UNIQUE (account_id,group_name,id)
);
CREATE UNIQUE INDEX private_service_name ON private_services(account_id,group_name,name) WHERE removed_at IS NULL;

CREATE TABLE service_jobs (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id uuid NOT NULL,
  group_name text NOT NULL,
  service_id uuid NOT NULL,
  caller_id uuid NOT NULL,
  state text NOT NULL DEFAULT 'uploading' CHECK (state IN ('uploading','running','succeeded','failed')),
  input_present boolean NOT NULL DEFAULT true,
  input_bytes bigint NOT NULL CHECK (input_bytes BETWEEN 0 AND 8589934592),
  input_hash text NOT NULL CHECK (input_hash ~ '^[0-9a-f]{64}$'),
  input_format text NOT NULL DEFAULT 'bin' CHECK (input_format IN ('apk','dmg','pkg','zip','tar','bin')),
  input_args_enc bytea,
  output_bytes bigint NOT NULL DEFAULT 0 CHECK (output_bytes BETWEEN 0 AND 8589934592),
  output_hash text NOT NULL DEFAULT '' CHECK (output_hash = '' OR output_hash ~ '^[0-9a-f]{64}$'),
  failure text NOT NULL DEFAULT '',
  attempts integer NOT NULL DEFAULT 0,
  execution_lease_hash text CHECK (execution_lease_hash IS NULL OR execution_lease_hash ~ '^[0-9a-f]{64}$'),
  execution_lease_owner_hash text CHECK (execution_lease_owner_hash IS NULL OR execution_lease_owner_hash ~ '^[0-9a-f]{64}$'),
  execution_lease_expires_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL DEFAULT now() + interval '7 days',
  finished_at timestamptz,
  CHECK ((execution_lease_hash IS NULL) = (execution_lease_owner_hash IS NULL)),
  CHECK ((execution_lease_hash IS NULL) = (execution_lease_expires_at IS NULL)),
  CHECK (input_present OR (input_bytes = 0 AND input_hash = 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855')),
  FOREIGN KEY (account_id,group_name,caller_id) REFERENCES service_devices(account_id,group_name,id) ON DELETE CASCADE,
  FOREIGN KEY (account_id,group_name,service_id) REFERENCES private_services(account_id,group_name,id) ON DELETE CASCADE
);
CREATE INDEX service_jobs_pending ON service_jobs(expires_at) WHERE finished_at IS NULL;
CREATE INDEX service_jobs_execution_lease ON service_jobs(execution_lease_expires_at) WHERE finished_at IS NULL AND execution_lease_hash IS NOT NULL;

-- 每次调用、每次领取各有独立记录。传输失败也留痕。
CREATE TABLE service_transfers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  job_id uuid NOT NULL REFERENCES service_jobs ON DELETE CASCADE,
  direction text NOT NULL CHECK (direction IN ('upload','download')),
  transport text CHECK (transport IN ('p2p','ws')),
  expected_bytes bigint NOT NULL CHECK (expected_bytes BETWEEN 0 AND 8589934592),
  relayed_bytes bigint NOT NULL DEFAULT 0 CHECK (relayed_bytes BETWEEN 0 AND 8589934592),
  transferred_bytes bigint NOT NULL DEFAULT 0 CHECK (transferred_bytes BETWEEN 0 AND 8589934592),
  failure text NOT NULL DEFAULT '' CHECK (failure IN ('','connection_lost','integrity_mismatch','invalid_frame','unavailable','peer_timeout','signaling_disconnected','invalid_signal','p2p_timeout','unsupported_signal')),
  created_at timestamptz NOT NULL DEFAULT now(),
  started_at timestamptz,
  completed_at timestamptz
);
CREATE INDEX service_transfers_job ON service_transfers(job_id);
CREATE UNIQUE INDEX service_once ON service_transfers(job_id) WHERE direction='upload';

-- +goose Down
DROP TABLE service_transfers, service_jobs, private_services, service_devices;
