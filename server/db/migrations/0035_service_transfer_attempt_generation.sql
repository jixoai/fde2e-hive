-- +goose Up
-- Track each transfer attempt so a stale connection/worker cannot overwrite
-- state owned by a newer attempt. Activation increments this column.
ALTER TABLE service_transfers ADD COLUMN attempt_generation integer NOT NULL DEFAULT 0;
ALTER TABLE service_transfers ADD CONSTRAINT service_transfers_attempt_generation_check
  CHECK (attempt_generation >= 0);

-- +goose Down
ALTER TABLE service_transfers DROP CONSTRAINT service_transfers_attempt_generation_check;
ALTER TABLE service_transfers DROP COLUMN attempt_generation;
