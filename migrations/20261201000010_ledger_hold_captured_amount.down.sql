ALTER TABLE ledger_holds DROP CONSTRAINT IF EXISTS ledger_holds_captured_within_amount;
ALTER TABLE ledger_holds DROP COLUMN IF EXISTS captured_amount;
