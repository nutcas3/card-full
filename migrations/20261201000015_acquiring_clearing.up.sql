CREATE TYPE clearing_batch_status AS ENUM ('INGESTED', 'PROCESSED', 'FAILED');
CREATE TYPE acquiring_clearing_status AS ENUM ('MATCHED', 'VARIANCE', 'FORCE_POSTED', 'DUPLICATE', 'UNMATCHED');

CREATE TABLE clearing_batches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    source TEXT NOT NULL,
    format TEXT NOT NULL,
    record_count INTEGER NOT NULL DEFAULT 0,
    file_hash TEXT NOT NULL CHECK (char_length(file_hash) = 64),
    status clearing_batch_status NOT NULL,
    error TEXT,
    ingested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    processed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE acquiring_clearing_records (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id UUID NOT NULL REFERENCES clearing_batches(id),
    sequence INTEGER NOT NULL,
    transaction_id UUID REFERENCES acquiring_transactions(id),
    merchant_code TEXT NOT NULL,
    stan TEXT,
    rrn TEXT,
    approval_code TEXT,
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    status acquiring_clearing_status NOT NULL,
    variance_amount NUMERIC(38, 18) NOT NULL DEFAULT 0,
    detail TEXT,
    occurred_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (batch_id, sequence)
);

CREATE INDEX idx_acquiring_clearing_batch ON acquiring_clearing_records(batch_id);
CREATE INDEX idx_acquiring_clearing_network ON acquiring_clearing_records(merchant_code, stan, rrn);
