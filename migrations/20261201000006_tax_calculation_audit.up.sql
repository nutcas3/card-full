CREATE TYPE tax_liability_direction AS ENUM ('COLLECTED', 'WITHHELD', 'REVERSE_CHARGE', 'EXEMPT');

CREATE TABLE tax_packages (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    package TEXT NOT NULL,
    version TEXT NOT NULL,
    jurisdiction TEXT NOT NULL,
    effective_from TIMESTAMPTZ NOT NULL,
    effective_to TIMESTAMPTZ,
    checksum TEXT NOT NULL UNIQUE CHECK (char_length(checksum) = 64),
    payload TEXT NOT NULL,
    source_file TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (package, version),
    CHECK (effective_to IS NULL OR effective_to > effective_from)
);

CREATE INDEX idx_tax_packages_effective ON tax_packages(jurisdiction, effective_from, effective_to);

CREATE TABLE tax_calculations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT UNIQUE,
    merchant_id TEXT,
    fee_nature TEXT NOT NULL,
    currency TEXT NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    input_hash TEXT NOT NULL CHECK (char_length(input_hash) = 64),
    input JSONB NOT NULL,
    output JSONB NOT NULL,
    evaluator TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_tax_calculations_merchant ON tax_calculations(merchant_id, occurred_at DESC);
CREATE INDEX idx_tax_calculations_input_hash ON tax_calculations(input_hash);

CREATE TABLE tax_calculation_lines (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    calculation_id UUID NOT NULL REFERENCES tax_calculations(id),
    sequence INTEGER NOT NULL,
    rule_id TEXT NOT NULL,
    package_id UUID REFERENCES tax_packages(id),
    package_code TEXT NOT NULL,
    package_version TEXT NOT NULL,
    package_checksum TEXT NOT NULL CHECK (char_length(package_checksum) = 64),
    tax_type TEXT NOT NULL CHECK (tax_type IN ('VAT', 'WHT', 'ROYALTY', 'SALES_TAX', 'EXCISE', 'CUSTOM')),
    classification TEXT NOT NULL,
    rate NUMERIC(38, 18) NOT NULL CHECK (rate >= 0),
    taxable_base NUMERIC(38, 18) NOT NULL CHECK (taxable_base >= 0),
    amount NUMERIC(38, 18) NOT NULL CHECK (amount >= 0),
    liability_direction tax_liability_direction NOT NULL,
    remittance_target TEXT,
    trace JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (calculation_id, sequence)
);

CREATE INDEX idx_tax_calculation_lines_liability ON tax_calculation_lines(tax_type, liability_direction, remittance_target);

CREATE OR REPLACE FUNCTION prevent_tax_history_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'tax calculation history is immutable';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER tax_calculations_no_update
    BEFORE UPDATE ON tax_calculations
    FOR EACH ROW EXECUTE FUNCTION prevent_tax_history_mutation();

CREATE TRIGGER tax_calculations_no_delete
    BEFORE DELETE ON tax_calculations
    FOR EACH ROW EXECUTE FUNCTION prevent_tax_history_mutation();

CREATE TRIGGER tax_calculation_lines_no_update
    BEFORE UPDATE ON tax_calculation_lines
    FOR EACH ROW EXECUTE FUNCTION prevent_tax_history_mutation();

CREATE TRIGGER tax_calculation_lines_no_delete
    BEFORE DELETE ON tax_calculation_lines
    FOR EACH ROW EXECUTE FUNCTION prevent_tax_history_mutation();
