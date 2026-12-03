CREATE TYPE fx_conversion_kind AS ENUM ('ESTIMATE', 'ACTUAL');

CREATE TABLE fx_quotes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    base_asset TEXT NOT NULL REFERENCES assets(code),
    quote_asset TEXT NOT NULL REFERENCES assets(code),
    mid_rate NUMERIC(38, 18) NOT NULL CHECK (mid_rate > 0),
    spread_rate NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (spread_rate >= 0 AND spread_rate < 1),
    effective_rate NUMERIC(38, 18) NOT NULL CHECK (effective_rate > 0),
    source TEXT NOT NULL,
    quoted_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    request_hash TEXT NOT NULL CHECK (char_length(request_hash) = 64),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (base_asset <> quote_asset)
);

CREATE TABLE fx_conversions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    quote_id UUID NOT NULL REFERENCES fx_quotes(id),
    kind fx_conversion_kind NOT NULL,
    reference_type TEXT NOT NULL,
    reference_id TEXT NOT NULL,
    base_amount NUMERIC(38, 18) NOT NULL CHECK (base_amount > 0),
    quote_amount NUMERIC(38, 18) NOT NULL CHECK (quote_amount > 0),
    journal_entry_id UUID,
    variance_journal_entry_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_fx_conversions_reference ON fx_conversions(reference_type, reference_id);
