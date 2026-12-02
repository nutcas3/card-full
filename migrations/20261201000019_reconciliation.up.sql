CREATE TYPE reconciliation_run_status AS ENUM ('RUNNING', 'COMPLETED', 'FAILED');
CREATE TYPE break_status AS ENUM ('OPEN', 'RESOLVED');

CREATE TABLE settlement_evidence (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    source TEXT NOT NULL,
    reference TEXT NOT NULL,
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    counterparty TEXT,
    occurred_at TIMESTAMPTZ NOT NULL,
    raw JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (source, reference)
);

CREATE TABLE reconciliation_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    scope TEXT NOT NULL,
    period_start TIMESTAMPTZ NOT NULL,
    period_end TIMESTAMPTZ NOT NULL,
    status reconciliation_run_status NOT NULL,
    internal_count INTEGER NOT NULL DEFAULT 0,
    external_count INTEGER NOT NULL DEFAULT 0,
    internal_hash TEXT NOT NULL DEFAULT '',
    external_hash TEXT NOT NULL DEFAULT '',
    error TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ
);

CREATE TABLE reconciliation_breaks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id UUID NOT NULL REFERENCES reconciliation_runs(id),
    classification TEXT NOT NULL,
    internal_reference TEXT,
    external_reference TEXT,
    amount NUMERIC(38, 18),
    asset_code TEXT,
    detail TEXT,
    status break_status NOT NULL DEFAULT 'OPEN',
    resolution TEXT,
    suspense_journal_entry_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at TIMESTAMPTZ
);

CREATE INDEX idx_reconciliation_breaks_run ON reconciliation_breaks(run_id);
CREATE INDEX idx_reconciliation_breaks_open ON reconciliation_breaks(status) WHERE status = 'OPEN';
