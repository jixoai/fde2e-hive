-- +goose Up
-- Bind every result download transfer to the authorized device that requested it.
ALTER TABLE service_transfers
  ADD COLUMN requester_id uuid REFERENCES service_devices(id) ON DELETE CASCADE;

UPDATE service_transfers t
SET requester_id=j.caller_id
FROM service_jobs j
WHERE t.job_id=j.id AND t.direction='download';

ALTER TABLE service_transfers
  ADD CONSTRAINT service_transfer_requester_direction CHECK (
    (direction='upload' AND requester_id IS NULL) OR
    (direction='download' AND requester_id IS NOT NULL)
  );

CREATE INDEX service_transfers_requester ON service_transfers(requester_id) WHERE requester_id IS NOT NULL;

-- +goose Down
DROP INDEX service_transfers_requester;
ALTER TABLE service_transfers DROP CONSTRAINT service_transfer_requester_direction;
ALTER TABLE service_transfers DROP COLUMN requester_id;
