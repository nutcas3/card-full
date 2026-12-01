ALTER TABLE ledger_holds
    ADD COLUMN request_hash TEXT CHECK (request_hash IS NULL OR char_length(request_hash) = 64);

CREATE INDEX idx_ledger_holds_request_hash ON ledger_holds(request_hash);
