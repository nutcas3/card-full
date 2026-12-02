CREATE TYPE payout_status AS ENUM ('CREATED', 'COMPLIANCE_CHECKED', 'FUNDS_RESERVED', 'SUBMITTED', 'ACCEPTED', 'PENDING', 'SETTLED', 'FAILED', 'REFUND_QUEUED', 'CLOSED');

CREATE TABLE payouts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    rail TEXT NOT NULL,
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    destination JSONB NOT NULL,
    status payout_status NOT NULL,
    hold_id UUID,
    provider_reference TEXT,
    failure_reason TEXT,
    settlement_batch_id UUID,
    request_hash TEXT NOT NULL CHECK (char_length(request_hash) = 64),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_payouts_merchant ON payouts(merchant_id, created_at DESC);
CREATE INDEX idx_payouts_provider_reference ON payouts(provider_reference) WHERE provider_reference IS NOT NULL;
