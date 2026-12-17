-- +goose Up
-- Store public signing metadata centrally while all key material stays on the provider.
CREATE TABLE service_signing_keys (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id uuid NOT NULL,
  group_name text NOT NULL,
  provider_id uuid NOT NULL,
  name text NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9._-]{0,62}$'),
  kind text NOT NULL CHECK (kind IN ('android','apple')),
  fingerprint_algorithm text NOT NULL CHECK (fingerprint_algorithm = 'sha256'),
  fingerprint text NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
  valid_until timestamptz NOT NULL,
  notarization_configured boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz,
  CHECK (kind='apple' OR notarization_configured=false),
  FOREIGN KEY (account_id,group_name,provider_id) REFERENCES service_devices(account_id,group_name,id) ON DELETE CASCADE,
  UNIQUE (account_id,group_name,id),
  UNIQUE (account_id,group_name,provider_id,id)
);
CREATE UNIQUE INDEX service_signing_key_name ON service_signing_keys(account_id,group_name,provider_id,name) WHERE revoked_at IS NULL;
CREATE INDEX service_signing_keys_provider ON service_signing_keys(provider_id,created_at DESC);

ALTER TABLE private_services ADD COLUMN signing_key_id uuid;
ALTER TABLE private_services ADD COLUMN lineage_root_id uuid;
ALTER TABLE private_services ADD COLUMN lineage_key_ids uuid[] NOT NULL DEFAULT '{}';
ALTER TABLE private_services ADD CONSTRAINT private_services_signing_key_fk
  FOREIGN KEY (account_id,group_name,provider_id,signing_key_id)
  REFERENCES service_signing_keys(account_id,group_name,provider_id,id);
ALTER TABLE private_services ADD CONSTRAINT private_services_lineage_root_fk
  FOREIGN KEY (account_id,group_name,provider_id,lineage_root_id)
  REFERENCES service_signing_keys(account_id,group_name,provider_id,id);
ALTER TABLE private_services ADD CONSTRAINT private_services_lineage_root_check
  CHECK (lineage_root_id IS NULL OR (preset='android-sign' AND signing_key_id IS NOT NULL AND lineage_root_id<>signing_key_id));
ALTER TABLE private_services ADD CONSTRAINT private_services_lineage_key_ids_check
  CHECK ((lineage_root_id IS NULL AND cardinality(lineage_key_ids)=0) OR
         (lineage_root_id IS NOT NULL AND cardinality(lineage_key_ids)>0 AND lineage_root_id=lineage_key_ids[1]));
CREATE INDEX private_services_signing_key ON private_services(signing_key_id) WHERE signing_key_id IS NOT NULL;

-- +goose Down
DROP INDEX private_services_signing_key;
ALTER TABLE private_services DROP CONSTRAINT private_services_lineage_root_check;
ALTER TABLE private_services DROP CONSTRAINT private_services_lineage_key_ids_check;
ALTER TABLE private_services DROP COLUMN lineage_key_ids;
ALTER TABLE private_services DROP CONSTRAINT private_services_lineage_root_fk;
ALTER TABLE private_services DROP COLUMN lineage_root_id;
ALTER TABLE private_services DROP CONSTRAINT private_services_signing_key_fk;
ALTER TABLE private_services DROP COLUMN signing_key_id;
DROP TABLE service_signing_keys;
