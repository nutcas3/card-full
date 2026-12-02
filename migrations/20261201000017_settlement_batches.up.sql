CREATE TYPE settlement_batch_status AS ENUM ('CALCULATED', 'PAYOUT_CREATED', 'SETTLED', 'FAILED');

CREATE TABLE settlement_batches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    cutoff_at TIMESTAMPTZ NOT NULL,
    gross_captured NUMERIC(38, 18) NOT NULL DEFAULT 0,
    refunds NUMERIC(38, 18) NOT NULL DEFAULT 0,
    reserve_released NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (reserve_released >= 0),
    payout_amount NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (payout_amount >= 0),
    merchant_balance NUMERIC(38, 18) NOT NULL DEFAULT 0,
    reserve_balance NUMERIC(38, 18) NOT NULL DEFAULT 0,
    status settlement_batch_status NOT NULL,
    payout_id UUID REFERENCES payouts(id),
    request_hash TEXT NOT NULL CHECK (char_length(request_hash) = 64),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE acquiring_events ADD COLUMN settlement_batch_id UUID REFERENCES settlement_batches(id);
CREATE INDEX idx_acquiring_events_unsettled ON acquiring_events(transaction_id) WHERE settlement_batch_id IS NULL;
CREATE INDEX idx_settlement_batches_merchant ON settlement_batches(merchant_id, created_at DESC);
