CREATE TABLE clearing_records (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    card_id UUID NOT NULL REFERENCES cards(id),
    authorization_id UUID REFERENCES card_authorizations(id),
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    stan TEXT NOT NULL,
    rrn TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('CLEARED', 'PARTIALLY_CLEARED', 'FORCE_POSTED')),
    capture_journal_entry_id UUID REFERENCES journal_entries(id),
    mismatch_amount NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (mismatch_amount >= 0),
    force_post BOOLEAN NOT NULL DEFAULT FALSE,
    request_hash TEXT NOT NULL CHECK (char_length(request_hash) = 64),
    occurred_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_clearing_records_card ON clearing_records(card_id, occurred_at DESC);
CREATE INDEX idx_clearing_records_authorization ON clearing_records(authorization_id);
CREATE INDEX idx_clearing_records_network_reference ON clearing_records(card_id, stan, rrn);
