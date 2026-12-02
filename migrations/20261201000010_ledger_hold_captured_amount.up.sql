ALTER TABLE ledger_holds
    ADD COLUMN captured_amount NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (captured_amount >= 0);

ALTER TABLE ledger_holds
    ADD CONSTRAINT ledger_holds_captured_within_amount CHECK (captured_amount <= amount);
