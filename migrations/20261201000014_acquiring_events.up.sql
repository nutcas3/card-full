CREATE TABLE acquiring_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    transaction_id UUID NOT NULL REFERENCES acquiring_transactions(id),
    type TEXT NOT NULL CHECK (type IN ('CAPTURE', 'REFUND')),
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    journal_entry_id UUID REFERENCES journal_entries(id),
    tax_calculation_id UUID REFERENCES tax_calculations(id),
    reason TEXT,
    occurred_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_acquiring_events_transaction ON acquiring_events(transaction_id, type);
