CREATE TYPE merchant_status AS ENUM ('PENDING', 'ACTIVE', 'SUSPENDED', 'CLOSED');

CREATE TABLE merchants (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    party_id UUID NOT NULL REFERENCES parties(id),
    code TEXT NOT NULL UNIQUE,
    mcc TEXT NOT NULL CHECK (mcc ~ '^[0-9]{4}$'),
    country TEXT NOT NULL CHECK (char_length(country) = 2),
    settlement_account_id UUID NOT NULL REFERENCES ledger_accounts(id),
    reserve_account_id UUID REFERENCES ledger_accounts(id),
    reserve_rate NUMERIC(10, 9) NOT NULL DEFAULT 0 CHECK (reserve_rate >= 0 AND reserve_rate <= 1),
    status merchant_status NOT NULL DEFAULT 'PENDING',
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_merchants_party ON merchants(party_id);

CREATE TABLE merchant_fee_schedules (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_id UUID NOT NULL REFERENCES merchants(id),
    version INTEGER NOT NULL CHECK (version > 0),
    effective_from TIMESTAMPTZ NOT NULL,
    mdr_rate NUMERIC(10, 9) NOT NULL CHECK (mdr_rate >= 0),
    fixed_fee NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (fixed_fee >= 0),
    interchange_rate NUMERIC(10, 9) NOT NULL DEFAULT 0 CHECK (interchange_rate >= 0),
    scheme_rate NUMERIC(10, 9) NOT NULL DEFAULT 0 CHECK (scheme_rate >= 0),
    gateway_fixed NUMERIC(38, 18) NOT NULL DEFAULT 0 CHECK (gateway_fixed >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (merchant_id, version)
);

CREATE INDEX idx_merchant_fee_schedules_effective ON merchant_fee_schedules(merchant_id, effective_from DESC);

CREATE OR REPLACE FUNCTION prevent_fee_schedule_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'merchant fee schedules are immutable';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER merchant_fee_schedules_no_update
    BEFORE UPDATE ON merchant_fee_schedules
    FOR EACH ROW EXECUTE FUNCTION prevent_fee_schedule_mutation();

CREATE TRIGGER merchant_fee_schedules_no_delete
    BEFORE DELETE ON merchant_fee_schedules
    FOR EACH ROW EXECUTE FUNCTION prevent_fee_schedule_mutation();
