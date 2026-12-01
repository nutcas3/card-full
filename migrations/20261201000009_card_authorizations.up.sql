CREATE TYPE authorization_status AS ENUM ('APPROVED', 'DECLINED', 'REVERSED', 'EXPIRED', 'PARTIALLY_CLEARED', 'CLEARED');

CREATE TABLE card_authorizations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    card_id UUID NOT NULL REFERENCES cards(id),
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    mcc TEXT,
    country TEXT,
    channel TEXT NOT NULL,
    stan TEXT NOT NULL,
    rrn TEXT NOT NULL,
    status authorization_status NOT NULL,
    response_code TEXT NOT NULL,
    reason TEXT,
    hold_id UUID REFERENCES ledger_holds(id),
    request_hash TEXT NOT NULL CHECK (char_length(request_hash) = 64),
    occurred_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (card_id, stan, rrn)
);

CREATE INDEX idx_card_authorizations_card ON card_authorizations(card_id, occurred_at DESC);
CREATE INDEX idx_card_authorizations_status ON card_authorizations(status) WHERE status IN ('APPROVED', 'PARTIALLY_CLEARED');
CREATE INDEX idx_card_authorizations_expiry ON card_authorizations(expires_at) WHERE status = 'APPROVED';
