CREATE TABLE webhook_deliveries (
    digest TEXT PRIMARY KEY,
    endpoint TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- deliveries are dedupe markers, not audit — pruning old rows is safe
CREATE INDEX idx_webhook_deliveries_received ON webhook_deliveries(received_at);
