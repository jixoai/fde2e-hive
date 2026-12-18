-- +goose Up
-- 异步服务任务回调（GitHub Webhook / Hive Tunnel）与 Android/Apple 签名密钥加密托管。
ALTER TABLE service_jobs ADD COLUMN callback_url text;
ALTER TABLE service_jobs ADD COLUMN callback_kind text;
ALTER TABLE service_jobs ADD COLUMN callback_tunnel_id uuid REFERENCES tunnel_endpoints(id) ON DELETE SET NULL;
ALTER TABLE service_jobs ADD COLUMN callback_event_type text;
ALTER TABLE service_jobs ADD COLUMN callback_headers_enc bytea;
ALTER TABLE service_jobs ADD COLUMN callback_secret_enc bytea;
ALTER TABLE service_jobs ADD COLUMN callback_status text NOT NULL DEFAULT 'none';
ALTER TABLE service_jobs ADD COLUMN callback_attempts integer NOT NULL DEFAULT 0;
ALTER TABLE service_jobs ADD COLUMN callback_last_status integer;
ALTER TABLE service_jobs ADD COLUMN callback_last_error text NOT NULL DEFAULT '';
ALTER TABLE service_jobs ADD COLUMN callback_next_attempt_at timestamptz;
ALTER TABLE service_jobs ADD COLUMN callback_delivered_at timestamptz;

ALTER TABLE service_jobs ADD CONSTRAINT service_jobs_callback_kind_check
  CHECK (callback_kind IS NULL OR callback_kind IN ('webhook', 'hive_tunnel'));
ALTER TABLE service_jobs ADD CONSTRAINT service_jobs_callback_status_check
  CHECK (callback_status IN ('none', 'armed', 'pending', 'delivered', 'failed'));
ALTER TABLE service_jobs ADD CONSTRAINT service_jobs_callback_attempts_check
  CHECK (callback_attempts >= 0);
ALTER TABLE service_jobs ADD CONSTRAINT service_jobs_callback_config_pair
  CHECK ((callback_url IS NULL AND callback_kind IS NULL AND callback_status = 'none')
    OR (callback_url IS NOT NULL AND callback_kind IS NOT NULL AND callback_status <> 'none'));

CREATE INDEX service_jobs_callback_pending
  ON service_jobs(callback_next_attempt_at, id)
  WHERE callback_status = 'pending';

ALTER TABLE service_signing_keys ADD COLUMN custody_mode text NOT NULL DEFAULT 'local_only';
ALTER TABLE service_signing_keys ADD COLUMN custody_blob_enc bytea;
ALTER TABLE service_signing_keys ADD COLUMN custody_meta_enc bytea;
ALTER TABLE service_signing_keys ADD COLUMN custody_sha256 text;
ALTER TABLE service_signing_keys ADD COLUMN custody_updated_at timestamptz;

ALTER TABLE service_signing_keys ADD CONSTRAINT service_signing_keys_custody_mode_check
  CHECK (custody_mode IN ('local_only', 'hive_encrypted'));
ALTER TABLE service_signing_keys ADD CONSTRAINT service_signing_keys_custody_sha256_check
  CHECK (custody_sha256 IS NULL OR custody_sha256 ~ '^[0-9a-f]{64}$');
ALTER TABLE service_signing_keys ADD CONSTRAINT service_signing_keys_custody_consistency
  CHECK ((custody_mode = 'local_only' AND custody_blob_enc IS NULL AND custody_meta_enc IS NULL AND custody_sha256 IS NULL)
    OR (custody_mode = 'hive_encrypted' AND custody_blob_enc IS NOT NULL AND custody_sha256 IS NOT NULL));

-- A same-group provider may use a hosted key after pulling it locally. Keep
-- account/group referential integrity while decoupling service provider_id
-- from the device that originally registered the key.
ALTER TABLE private_services DROP CONSTRAINT private_services_signing_key_fk;
ALTER TABLE private_services ADD CONSTRAINT private_services_signing_key_fk
  FOREIGN KEY (account_id,group_name,signing_key_id)
  REFERENCES service_signing_keys(account_id,group_name,id);
ALTER TABLE private_services DROP CONSTRAINT private_services_lineage_root_fk;
ALTER TABLE private_services ADD CONSTRAINT private_services_lineage_root_fk
  FOREIGN KEY (account_id,group_name,lineage_root_id)
  REFERENCES service_signing_keys(account_id,group_name,id);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION hive_guard_private_service_lineage_keys() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  key_ids uuid[];
  lineage_key uuid;
  found_key uuid;
  seen_keys uuid[] := '{}'::uuid[];
  expected_kind text;
BEGIN
  expected_kind := CASE
    WHEN NEW.preset='android-sign' THEN 'android'
    WHEN NEW.preset IN ('apple-sign','apple-notarize') THEN 'apple'
    ELSE NULL
  END;
  IF NEW.signing_key_id IS NOT NULL THEN
    SELECT k.id INTO found_key FROM service_signing_keys k
     WHERE k.id=NEW.signing_key_id AND k.account_id=NEW.account_id AND k.group_name=NEW.group_name
       AND (k.provider_id=NEW.provider_id OR k.custody_mode='hive_encrypted')
       AND k.kind=expected_kind AND k.revoked_at IS NULL AND k.valid_until>now()
     FOR KEY SHARE;
    IF NOT FOUND THEN
      RAISE EXCEPTION 'signing key must be active and available to the service provider'
        USING ERRCODE='23514', CONSTRAINT='private_services_signing_key_custody_guard';
    END IF;
  END IF;
  IF NEW.lineage_root_id IS NOT NULL THEN
    SELECT k.id INTO found_key FROM service_signing_keys k
     WHERE k.id=NEW.lineage_root_id AND k.account_id=NEW.account_id AND k.group_name=NEW.group_name
       AND (k.provider_id=NEW.provider_id OR k.custody_mode='hive_encrypted')
       AND k.kind='android' AND k.revoked_at IS NULL
     FOR KEY SHARE;
    IF NOT FOUND THEN
      RAISE EXCEPTION 'Android lineage root must be active and available to the service provider'
        USING ERRCODE='23514', CONSTRAINT='private_services_lineage_provider_guard';
    END IF;
  END IF;
  IF cardinality(NEW.lineage_key_ids)=0 THEN
    RETURN NEW;
  END IF;
  SELECT array_agg(key_id ORDER BY key_id) INTO key_ids FROM unnest(NEW.lineage_key_ids) AS keys(key_id);
  FOREACH lineage_key IN ARRAY key_ids LOOP
    IF lineage_key=ANY(seen_keys) THEN
      RAISE EXCEPTION 'Android lineage keys must be unique, active, and available to the service provider'
        USING ERRCODE='23514', CONSTRAINT='private_services_lineage_provider_guard';
    END IF;
    SELECT k.id INTO found_key FROM service_signing_keys k
     WHERE k.id=lineage_key AND k.account_id=NEW.account_id AND k.group_name=NEW.group_name
       AND (k.provider_id=NEW.provider_id OR k.custody_mode='hive_encrypted')
       AND k.kind='android' AND k.revoked_at IS NULL
     FOR KEY SHARE;
    IF NOT FOUND THEN
      RAISE EXCEPTION 'Android lineage keys must be unique, active, and available to the service provider'
        USING ERRCODE='23514', CONSTRAINT='private_services_lineage_provider_guard';
    END IF;
    seen_keys := array_append(seen_keys,lineage_key);
  END LOOP;
  RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION hive_guard_service_signing_key_lineage_updates() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM private_services p
     WHERE p.removed_at IS NULL AND (OLD.id=p.signing_key_id OR OLD.id=p.lineage_root_id OR OLD.id=ANY(p.lineage_key_ids))
       AND (NEW.account_id<>p.account_id OR NEW.group_name<>p.group_name OR
            (NEW.provider_id<>p.provider_id AND NEW.custody_mode<>'hive_encrypted') OR
            NEW.revoked_at IS NOT NULL OR
            ((OLD.id=p.lineage_root_id OR OLD.id=ANY(p.lineage_key_ids)) AND NEW.kind<>'android') OR
            (OLD.id=p.signing_key_id AND NEW.kind<>CASE
              WHEN p.preset='android-sign' THEN 'android'
              WHEN p.preset IN ('apple-sign','apple-notarize') THEN 'apple'
              ELSE NEW.kind END))
  ) THEN
    RAISE EXCEPTION 'cannot invalidate a signing key referenced by an active Android lineage'
      USING ERRCODE='23514', CONSTRAINT='service_signing_keys_lineage_update_guard';
  END IF;
  RETURN NEW;
END;
$$;
-- +goose StatementEnd
DROP TRIGGER service_signing_keys_lineage_update_guard ON service_signing_keys;
CREATE TRIGGER service_signing_keys_lineage_update_guard
  BEFORE UPDATE OF account_id,group_name,provider_id,kind,revoked_at,custody_mode
  ON service_signing_keys FOR EACH ROW
  EXECUTE FUNCTION hive_guard_service_signing_key_lineage_updates();
DROP TRIGGER private_services_lineage_provider_guard ON private_services;
CREATE TRIGGER private_services_lineage_provider_guard
  BEFORE INSERT OR UPDATE OF account_id,group_name,provider_id,preset,signing_key_id,lineage_root_id,lineage_key_ids
  ON private_services FOR EACH ROW
  EXECUTE FUNCTION hive_guard_private_service_lineage_keys();

-- +goose Down
-- Restore the provider-bound key relationship by retiring services that use
-- a key pulled from another provider. This keeps rollback referentially valid.
UPDATE service_jobs j SET state='failed',failure='removed',finished_at=now(),
  execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL,
  callback_status=CASE WHEN callback_status='armed' THEN 'pending' ELSE callback_status END,
  callback_next_attempt_at=CASE WHEN callback_status='armed' THEN now() ELSE callback_next_attempt_at END
FROM private_services p
WHERE p.id=j.service_id AND j.finished_at IS NULL AND p.removed_at IS NULL AND (
  EXISTS (SELECT 1 FROM service_signing_keys k WHERE k.id=p.signing_key_id AND k.provider_id<>p.provider_id)
  OR EXISTS (SELECT 1 FROM service_signing_keys k WHERE k.id=p.lineage_root_id AND k.provider_id<>p.provider_id)
  OR EXISTS (SELECT 1 FROM unnest(p.lineage_key_ids) lineage(key_id)
      JOIN service_signing_keys k ON k.id=lineage.key_id WHERE k.provider_id<>p.provider_id)
);

UPDATE private_services p SET removed_at=COALESCE(removed_at,now()),
  signing_key_id=NULL,lineage_root_id=NULL,lineage_key_ids='{}'::uuid[]
WHERE p.removed_at IS NULL AND (
  EXISTS (SELECT 1 FROM service_signing_keys k WHERE k.id=p.signing_key_id AND k.provider_id<>p.provider_id)
  OR EXISTS (SELECT 1 FROM service_signing_keys k WHERE k.id=p.lineage_root_id AND k.provider_id<>p.provider_id)
  OR EXISTS (SELECT 1 FROM unnest(p.lineage_key_ids) lineage(key_id)
      JOIN service_signing_keys k ON k.id=lineage.key_id WHERE k.provider_id<>p.provider_id)
);

DROP TRIGGER service_signing_keys_lineage_update_guard ON service_signing_keys;

ALTER TABLE service_signing_keys DROP CONSTRAINT service_signing_keys_custody_consistency;
ALTER TABLE service_signing_keys DROP CONSTRAINT service_signing_keys_custody_sha256_check;
ALTER TABLE service_signing_keys DROP CONSTRAINT service_signing_keys_custody_mode_check;
ALTER TABLE service_signing_keys DROP COLUMN custody_updated_at;
ALTER TABLE service_signing_keys DROP COLUMN custody_sha256;
ALTER TABLE service_signing_keys DROP COLUMN custody_meta_enc;
ALTER TABLE service_signing_keys DROP COLUMN custody_blob_enc;
ALTER TABLE service_signing_keys DROP COLUMN custody_mode;

ALTER TABLE private_services DROP CONSTRAINT private_services_lineage_root_fk;
ALTER TABLE private_services ADD CONSTRAINT private_services_lineage_root_fk
  FOREIGN KEY (account_id,group_name,provider_id,lineage_root_id)
  REFERENCES service_signing_keys(account_id,group_name,provider_id,id);
ALTER TABLE private_services DROP CONSTRAINT private_services_signing_key_fk;
ALTER TABLE private_services ADD CONSTRAINT private_services_signing_key_fk
  FOREIGN KEY (account_id,group_name,provider_id,signing_key_id)
  REFERENCES service_signing_keys(account_id,group_name,provider_id,id);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION hive_guard_private_service_lineage_keys() RETURNS trigger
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

CREATE OR REPLACE FUNCTION hive_guard_service_signing_key_lineage_updates() RETURNS trigger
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

DROP INDEX service_jobs_callback_pending;
ALTER TABLE service_jobs DROP CONSTRAINT service_jobs_callback_config_pair;
ALTER TABLE service_jobs DROP CONSTRAINT service_jobs_callback_attempts_check;
ALTER TABLE service_jobs DROP CONSTRAINT service_jobs_callback_status_check;
ALTER TABLE service_jobs DROP CONSTRAINT service_jobs_callback_kind_check;
ALTER TABLE service_jobs DROP COLUMN callback_delivered_at;
ALTER TABLE service_jobs DROP COLUMN callback_next_attempt_at;
ALTER TABLE service_jobs DROP COLUMN callback_last_error;
ALTER TABLE service_jobs DROP COLUMN callback_last_status;
ALTER TABLE service_jobs DROP COLUMN callback_attempts;
ALTER TABLE service_jobs DROP COLUMN callback_status;
ALTER TABLE service_jobs DROP COLUMN callback_secret_enc;
ALTER TABLE service_jobs DROP COLUMN callback_headers_enc;
ALTER TABLE service_jobs DROP COLUMN callback_event_type;
ALTER TABLE service_jobs DROP COLUMN callback_tunnel_id;
ALTER TABLE service_jobs DROP COLUMN callback_kind;
ALTER TABLE service_jobs DROP COLUMN callback_url;
