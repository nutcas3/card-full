CREATE TYPE acquiring_transaction_status AS ENUM ('AUTHORIZED', 'DECLINED', 'PARTIALLY_CAPTURED', 'CAPTURED', 'REVERSED', 'PARTIALLY_REFUNDED', 'REFUNDED');

CREATE TABLE acquiring_transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    status acquiring_transaction_status NOT NULL,
    captured_amount NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (captured_amount >= 0),
    refunded_amount NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (refunded_amount >= 0),
    approval_code TEXT,
    response_code TEXT NOT NULL,
    stan TEXT,
    rrn TEXT,
    card_token_ref TEXT NOT NULL,
    fee_schedule_id UUID REFERENCES merchant_fee_schedules(id),
    request_hash TEXT NOT NULL CHECK (char_length(request_hash) = 64),
    occurred_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (captured_amount <= amount),
    CHECK (refunded_amount <= captured_amount)
);

CREATE INDEX idx_acquiring_transactions_merchant ON acquiring_transactions(merchant_id, occurred_at DESC);
CREATE INDEX idx_acquiring_transactions_network ON acquiring_transactions(merchant_id, stan, rrn);
