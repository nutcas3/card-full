ALTER TABLE acquiring_events DROP COLUMN IF EXISTS settlement_batch_id;
DROP TABLE IF EXISTS settlement_batches;
DROP TYPE IF EXISTS settlement_batch_status;
