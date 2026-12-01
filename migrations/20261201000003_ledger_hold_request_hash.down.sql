DROP INDEX IF EXISTS idx_ledger_holds_request_hash;

ALTER TABLE ledger_holds
    DROP COLUMN IF EXISTS request_hash;
