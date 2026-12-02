CREATE TYPE invoice_status AS ENUM ('DRAFT', 'FINALIZED', 'SUBMITTED', 'ACCEPTED', 'REJECTED', 'CANCELLED');
CREATE TYPE credit_note_status AS ENUM ('FINALIZED', 'SUBMITTED', 'ACCEPTED', 'REJECTED');

CREATE TABLE invoice_sequences (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    next_number BIGINT NOT NULL DEFAULT 1
);

INSERT INTO invoice_sequences (id, next_number) VALUES (1, 1);

CREATE TABLE invoices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    customer_tax_id TEXT,
    sequence_number BIGINT UNIQUE,
    asset_code TEXT NOT NULL REFERENCES assets(code),
    status invoice_status NOT NULL,
    subtotal NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (subtotal >= 0),
    tax_total NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (tax_total >= 0),
    total NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (total >= 0),
    authority_reference TEXT,
    rejection_reason TEXT,
    request_hash TEXT NOT NULL CHECK (char_length(request_hash) = 64),
    finalized_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE invoice_lines (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id UUID NOT NULL REFERENCES invoices(id),
    sequence INTEGER NOT NULL,
    description TEXT NOT NULL,
    amount NUMERIC(38, 18) NOT NULL CHECK (amount >= 0),
    tax_amount NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (tax_amount >= 0),
    exempt BOOLEAN NOT NULL DEFAULT FALSE,
    fee_reference_type TEXT,
    fee_reference_id TEXT,
    tax_calculation_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (invoice_id, sequence)
);

CREATE TABLE credit_notes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    invoice_id UUID NOT NULL REFERENCES invoices(id),
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    reason TEXT NOT NULL,
    status credit_note_status NOT NULL,
    authority_reference TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE OR REPLACE FUNCTION enforce_finalized_invoice_immutability() RETURNS trigger AS $$
BEGIN
    IF (SELECT status FROM invoices WHERE id = COALESCE(NEW.invoice_id, OLD.invoice_id)) IN ('FINALIZED', 'SUBMITTED', 'ACCEPTED', 'REJECTED', 'CANCELLED') THEN
        RAISE EXCEPTION 'invoice lines of a finalized invoice are immutable' USING ERRCODE = 'raise_exception';
    END IF;
    RETURN COALESCE(NEW, OLD);
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER invoice_lines_immutable_after_finalize
    BEFORE UPDATE OR DELETE ON invoice_lines
    FOR EACH ROW EXECUTE FUNCTION enforce_finalized_invoice_immutability();
