CREATE TYPE treasury_transfer_status AS ENUM ('QUOTED', 'PENDING_PROVIDER', 'SUBMITTED', 'CONFIRMING', 'CONFIRMED', 'FAILED', 'RETURNED', 'CANCELLED');

CREATE TABLE treasury_transfers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    direction TEXT NOT NULL CHECK (direction IN ('INBOUND', 'OUTBOUND')),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    chain TEXT NOT NULL,
    network TEXT NOT NULL,
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    source_address TEXT NOT NULL,
    destination_address TEXT NOT NULL,
    status treasury_transfer_status NOT NULL,
    hold_id UUID,
    ledger_account_id UUID,
    provider_reference TEXT,
    chain_transaction_hash TEXT,
    confirmations INTEGER NOT NULL DEFAULT 0,
    required_confirmations INTEGER NOT NULL DEFAULT 1,
    screening_result JSONB,
    failure_reason TEXT,
    request_hash TEXT NOT NULL CHECK (char_length(request_hash) = 64),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_treasury_transfers_provider ON treasury_transfers(provider_reference) WHERE provider_reference IS NOT NULL;
CREATE INDEX idx_treasury_transfers_chain_hash ON treasury_transfers(chain_transaction_hash) WHERE chain_transaction_hash IS NOT NULL;
