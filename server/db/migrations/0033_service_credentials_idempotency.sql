-- +goose Up
-- Provider device credentials have a bounded lifetime and support a short
-- overlap while clients replace their local copy after rotation.
ALTER TABLE service_devices
  ADD COLUMN secret_expires_at timestamptz,
  ADD COLUMN previous_secret_hash text,
  ADD COLUMN previous_secret_expires_at timestamptz,
  ADD COLUMN credential_rotation_key_hash text;

UPDATE service_devices
   SET secret_expires_at=now() + interval '90 days';

ALTER TABLE service_devices
  ALTER COLUMN secret_expires_at SET NOT NULL,
  ALTER COLUMN secret_expires_at SET DEFAULT now() + interval '90 days',
  ADD CONSTRAINT service_devices_secret_hash_format
    CHECK (secret_hash ~ '^[0-9a-f]{64}$'),
  ADD CONSTRAINT service_devices_previous_secret_hash_format
    CHECK (previous_secret_hash IS NULL OR previous_secret_hash ~ '^[0-9a-f]{64}$'),
  ADD CONSTRAINT service_devices_credential_rotation_key_hash_format
    CHECK (credential_rotation_key_hash IS NULL OR credential_rotation_key_hash ~ '^[0-9a-f]{64}$'),
  ADD CONSTRAINT service_devices_previous_secret_lifetime
    CHECK ((previous_secret_hash IS NULL) = (previous_secret_expires_at IS NULL));

CREATE UNIQUE INDEX service_device_previous_secret_uq
  ON service_devices(previous_secret_hash) WHERE previous_secret_hash IS NOT NULL;
CREATE INDEX service_devices_secret_expiry
  ON service_devices(secret_expires_at) WHERE revoked_at IS NULL;

-- Idempotency is scoped to the requesting device and service job. A key can
-- be reused after job retention/GC removes the original record.
ALTER TABLE service_jobs
  ADD COLUMN idempotency_key text,
  ADD COLUMN idempotency_fingerprint text;
ALTER TABLE service_jobs ADD CONSTRAINT service_jobs_idempotency_key_format
  CHECK (idempotency_key IS NULL OR idempotency_key ~ '^[A-Za-z0-9._:-]{16,128}$');
ALTER TABLE service_jobs ADD CONSTRAINT service_jobs_idempotency_fingerprint_format
  CHECK (idempotency_fingerprint IS NULL OR idempotency_fingerprint ~ '^[0-9a-f]{64}$');
ALTER TABLE service_jobs ADD CONSTRAINT service_jobs_idempotency_pair
  CHECK ((idempotency_key IS NULL) = (idempotency_fingerprint IS NULL));
CREATE UNIQUE INDEX service_jobs_idempotency_uq
  ON service_jobs(account_id,caller_id,idempotency_key) WHERE idempotency_key IS NOT NULL;

ALTER TABLE service_transfers ADD COLUMN idempotency_key text;
ALTER TABLE service_transfers ADD CONSTRAINT service_transfers_idempotency_key_format
  CHECK (idempotency_key IS NULL OR idempotency_key ~ '^[A-Za-z0-9._:-]{16,128}$');
CREATE UNIQUE INDEX service_download_idempotency_uq
  ON service_transfers(job_id,requester_id,idempotency_key)
  WHERE direction='download' AND idempotency_key IS NOT NULL AND completed_at IS NULL AND failure='';

CREATE INDEX service_jobs_retention
  ON service_jobs(expires_at,id) WHERE finished_at IS NOT NULL;

-- Transfer requester scope is duplicated deliberately so PostgreSQL can
-- enforce that download requesters belong to the job's same account and group.
ALTER TABLE service_jobs
  ADD CONSTRAINT service_jobs_account_group_id_uq UNIQUE (account_id,group_name,id);
ALTER TABLE service_transfers
  ADD COLUMN account_id uuid,
  ADD COLUMN group_name text;
UPDATE service_transfers t
   SET account_id=j.account_id,group_name=j.group_name
  FROM service_jobs j WHERE j.id=t.job_id;
ALTER TABLE service_transfers
  ALTER COLUMN account_id SET NOT NULL,
  ALTER COLUMN group_name SET NOT NULL,
  ADD CONSTRAINT service_transfers_job_scope_fk
    FOREIGN KEY (account_id,group_name,job_id)
    REFERENCES service_jobs(account_id,group_name,id) ON DELETE CASCADE,
  DROP CONSTRAINT service_transfers_requester_id_fkey,
  ADD CONSTRAINT service_transfers_requester_scope_fk
    FOREIGN KEY (account_id,group_name,requester_id)
    REFERENCES service_devices(account_id,group_name,id) ON DELETE CASCADE;

-- Revoke and disable any already-ambiguous duplicate certificate identities
-- before enforcing uniqueness. Jobs cannot continue with an uncertain key.
WITH duplicate_fingerprints AS (
  SELECT account_id,group_name,provider_id,fingerprint
    FROM service_signing_keys
   WHERE revoked_at IS NULL
   GROUP BY account_id,group_name,provider_id,fingerprint
  HAVING count(*)>1
), duplicate_keys AS (
  SELECT k.id FROM service_signing_keys k
  JOIN duplicate_fingerprints d USING (account_id,group_name,provider_id,fingerprint)
), disabled_services AS (
  UPDATE private_services p SET removed_at=COALESCE(p.removed_at,now())
   WHERE p.removed_at IS NULL AND (
     p.signing_key_id IN (SELECT id FROM duplicate_keys) OR
     p.lineage_root_id IN (SELECT id FROM duplicate_keys) OR
     p.lineage_key_ids && ARRAY(SELECT id FROM duplicate_keys)
   )
   RETURNING p.id
)
UPDATE service_jobs j SET state='failed',failure='signing_failed',finished_at=now(),
  execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL
 WHERE j.service_id IN (SELECT id FROM disabled_services) AND j.finished_at IS NULL;

UPDATE service_signing_keys k SET revoked_at=now()
 WHERE k.revoked_at IS NULL AND EXISTS (
   SELECT 1 FROM service_signing_keys duplicate
   WHERE duplicate.account_id=k.account_id AND duplicate.group_name=k.group_name
     AND duplicate.provider_id=k.provider_id AND duplicate.fingerprint=k.fingerprint
     AND duplicate.revoked_at IS NULL AND duplicate.id<>k.id
 );

CREATE UNIQUE INDEX service_signing_keys_active_fingerprint_uq
  ON service_signing_keys(account_id,group_name,provider_id,fingerprint)
  WHERE revoked_at IS NULL;

-- Arrays cannot have a declarative foreign key per element. This trigger
-- validates each lineage key against the service's provider/account/group.
-- +goose StatementBegin
CREATE FUNCTION hive_guard_private_service_lineage_keys() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  key_ids uuid[];
  lineage_key uuid;
  found_key uuid;
  seen_keys uuid[] := '{}'::uuid[];
BEGIN
  IF cardinality(NEW.lineage_key_ids)=0 THEN
    RETURN NEW;
  END IF;
  SELECT array_agg(key_id ORDER BY key_id) INTO key_ids FROM unnest(NEW.lineage_key_ids) AS keys(key_id);
  FOREACH lineage_key IN ARRAY key_ids LOOP
    IF lineage_key=ANY(seen_keys) THEN
      RAISE EXCEPTION 'Android lineage keys must be unique, active, and belong to the service provider'
        USING ERRCODE='23514', CONSTRAINT='private_services_lineage_provider_guard';
    END IF;
    SELECT k.id INTO found_key FROM service_signing_keys k
     WHERE k.id=lineage_key AND k.account_id=NEW.account_id AND k.group_name=NEW.group_name
       AND k.provider_id=NEW.provider_id AND k.kind='android' AND k.revoked_at IS NULL
     FOR KEY SHARE;
    IF NOT FOUND THEN
      RAISE EXCEPTION 'Android lineage keys must be unique, active, and belong to the service provider'
        USING ERRCODE='23514', CONSTRAINT='private_services_lineage_provider_guard';
    END IF;
    seen_keys := array_append(seen_keys,lineage_key);
  END LOOP;
  RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER private_services_lineage_provider_guard
  BEFORE INSERT OR UPDATE OF account_id,group_name,provider_id,lineage_key_ids
  ON private_services FOR EACH ROW
  EXECUTE FUNCTION hive_guard_private_service_lineage_keys();

-- +goose StatementBegin
CREATE FUNCTION hive_guard_service_signing_key_lineage_updates() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM private_services p
     WHERE p.removed_at IS NULL AND OLD.id=ANY(p.lineage_key_ids)
       AND (NEW.account_id<>p.account_id OR NEW.group_name<>p.group_name OR
            NEW.provider_id<>p.provider_id OR NEW.kind<>'android' OR NEW.revoked_at IS NOT NULL)
  ) THEN
    RAISE EXCEPTION 'cannot invalidate a signing key referenced by an active Android lineage'
      USING ERRCODE='23514', CONSTRAINT='service_signing_keys_lineage_update_guard';
  END IF;
  RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER service_signing_keys_lineage_update_guard
  BEFORE UPDATE OF account_id,group_name,provider_id,kind,revoked_at
  ON service_signing_keys FOR EACH ROW
  EXECUTE FUNCTION hive_guard_service_signing_key_lineage_updates();

-- +goose Down
DROP TRIGGER service_signing_keys_lineage_update_guard ON service_signing_keys;
DROP FUNCTION hive_guard_service_signing_key_lineage_updates();
DROP TRIGGER private_services_lineage_provider_guard ON private_services;
DROP FUNCTION hive_guard_private_service_lineage_keys();
DROP INDEX service_signing_keys_active_fingerprint_uq;
ALTER TABLE service_transfers DROP CONSTRAINT service_transfers_requester_scope_fk;
ALTER TABLE service_transfers ADD CONSTRAINT service_transfers_requester_id_fkey
  FOREIGN KEY (requester_id) REFERENCES service_devices(id) ON DELETE CASCADE;
ALTER TABLE service_transfers DROP CONSTRAINT service_transfers_job_scope_fk;
ALTER TABLE service_transfers DROP COLUMN group_name;
ALTER TABLE service_transfers DROP COLUMN account_id;
ALTER TABLE service_jobs DROP CONSTRAINT service_jobs_account_group_id_uq;
DROP INDEX service_jobs_retention;
DROP INDEX service_download_idempotency_uq;
ALTER TABLE service_transfers DROP CONSTRAINT service_transfers_idempotency_key_format;
ALTER TABLE service_transfers DROP COLUMN idempotency_key;
DROP INDEX service_jobs_idempotency_uq;
ALTER TABLE service_jobs DROP CONSTRAINT service_jobs_idempotency_key_format;
ALTER TABLE service_jobs DROP CONSTRAINT service_jobs_idempotency_fingerprint_format;
ALTER TABLE service_jobs DROP CONSTRAINT service_jobs_idempotency_pair;
ALTER TABLE service_jobs DROP COLUMN idempotency_fingerprint;
ALTER TABLE service_jobs DROP COLUMN idempotency_key;
DROP INDEX service_devices_secret_expiry;
DROP INDEX service_device_previous_secret_uq;
ALTER TABLE service_devices DROP CONSTRAINT service_devices_previous_secret_lifetime;
ALTER TABLE service_devices DROP CONSTRAINT service_devices_credential_rotation_key_hash_format;
ALTER TABLE service_devices DROP CONSTRAINT service_devices_previous_secret_hash_format;
ALTER TABLE service_devices DROP CONSTRAINT service_devices_secret_hash_format;
ALTER TABLE service_devices DROP COLUMN previous_secret_expires_at;
ALTER TABLE service_devices DROP COLUMN previous_secret_hash;
ALTER TABLE service_devices DROP COLUMN credential_rotation_key_hash;
ALTER TABLE service_devices DROP COLUMN secret_expires_at;
