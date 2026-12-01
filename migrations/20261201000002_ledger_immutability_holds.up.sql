ALTER TABLE journal_entries
    ADD COLUMN reverses_journal_entry_id UUID REFERENCES journal_entries(id),
    ADD COLUMN reversal_reason TEXT,
    ADD COLUMN request_hash TEXT CHECK (request_hash IS NULL OR char_length(request_hash) = 64);

CREATE UNIQUE INDEX idx_journal_entries_single_reversal
    ON journal_entries(reverses_journal_entry_id)
    WHERE reverses_journal_entry_id IS NOT NULL;

CREATE INDEX idx_journal_entries_request_hash ON journal_entries(request_hash);

CREATE TYPE ledger_hold_status AS ENUM ('ACTIVE', 'CAPTURED', 'RELEASED', 'EXPIRED');

CREATE TABLE ledger_holds (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES ledger_accounts(id),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    status ledger_hold_status NOT NULL DEFAULT 'ACTIVE',
    reference_type TEXT,
    reference_id TEXT,
    idempotency_key TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ,
    captured_journal_entry_id UUID REFERENCES journal_entries(id),
    release_journal_entry_id UUID REFERENCES journal_entries(id),
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    released_at TIMESTAMPTZ
);

CREATE INDEX idx_ledger_holds_account_status ON ledger_holds(account_id, status);
CREATE INDEX idx_ledger_holds_reference ON ledger_holds(reference_type, reference_id);
CREATE INDEX idx_ledger_holds_expiry ON ledger_holds(expires_at) WHERE status = 'ACTIVE';

CREATE OR REPLACE FUNCTION prevent_ledger_history_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'ledger history is immutable';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER journal_entries_no_update
    BEFORE UPDATE ON journal_entries
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_history_mutation();

CREATE TRIGGER journal_entries_no_delete
    BEFORE DELETE ON journal_entries
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_history_mutation();

CREATE TRIGGER postings_no_update
    BEFORE UPDATE ON postings
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_history_mutation();

CREATE TRIGGER postings_no_delete
    BEFORE DELETE ON postings
    FOR EACH ROW EXECUTE FUNCTION prevent_ledger_history_mutation();
