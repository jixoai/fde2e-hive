-- +goose Up
-- Empty allow-lists previously meant group-wide access. Disable those legacy
-- services before making explicit authorization a database invariant.
UPDATE private_services
   SET allowed_devices=ARRAY[provider_id::text], removed_at=COALESCE(removed_at,now())
 WHERE cardinality(allowed_devices)=0;

ALTER TABLE private_services
  ADD CONSTRAINT private_services_allowed_devices_nonempty
  CHECK (cardinality(allowed_devices)>0);

-- Android services must have a server-side application identity before they
-- remain active. Existing unbound services are disabled and must be registered
-- again with --package-id.
ALTER TABLE private_services ADD COLUMN android_package_id text;
UPDATE private_services
   SET removed_at=COALESCE(removed_at,now())
 WHERE preset='android-sign';
ALTER TABLE private_services
  ADD CONSTRAINT private_services_android_package_id_check
  CHECK (
    (preset='android-sign' AND
      (android_package_id IS NULL OR android_package_id ~ '^[A-Za-z][A-Za-z0-9_]*([.][A-Za-z][A-Za-z0-9_]*)+$'))
    OR (preset<>'android-sign' AND android_package_id IS NULL)
  );
ALTER TABLE private_services
  ADD CONSTRAINT private_services_android_package_active_check
  CHECK (preset<>'android-sign' OR android_package_id IS NOT NULL OR removed_at IS NOT NULL);

-- +goose Down
ALTER TABLE private_services DROP CONSTRAINT private_services_android_package_active_check;
ALTER TABLE private_services DROP CONSTRAINT private_services_android_package_id_check;
ALTER TABLE private_services DROP COLUMN android_package_id;
ALTER TABLE private_services DROP CONSTRAINT private_services_allowed_devices_nonempty;
