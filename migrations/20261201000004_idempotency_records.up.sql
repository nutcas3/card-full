CREATE TYPE idempotency_record_status AS ENUM ('IN_PROGRESS', 'COMPLETED', 'FAILED');

CREATE TABLE idempotency_records (
    scope TEXT NOT NULL,
    key TEXT NOT NULL,
    request_hash TEXT NOT NULL CHECK (char_length(request_hash) = 64),
    status idempotency_record_status NOT NULL DEFAULT 'IN_PROGRESS',
    response_status INTEGER CHECK (response_status BETWEEN 100 AND 599),
    response_body JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ,
    PRIMARY KEY (scope, key)
);

CREATE INDEX idx_idempotency_records_status ON idempotency_records(status, created_at);
