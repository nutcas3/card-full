CREATE TYPE party_type AS ENUM ('INDIVIDUAL', 'BUSINESS', 'MERCHANT', 'PROVIDER');
CREATE TYPE kyc_status AS ENUM ('PENDING', 'APPROVED', 'REJECTED', 'REVIEW');
CREATE TYPE card_status AS ENUM ('PENDING', 'ACTIVE', 'FROZEN', 'TERMINATED', 'EXPIRED', 'REPLACED');

CREATE TABLE parties (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    type party_type NOT NULL,
    legal_name TEXT NOT NULL,
    country TEXT NOT NULL CHECK (char_length(country) = 2),
    resident BOOLEAN NOT NULL DEFAULT FALSE,
    tax_id_ref TEXT,
    kyc_status kyc_status NOT NULL DEFAULT 'PENDING',
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_parties_type ON parties(type, kyc_status);

CREATE TABLE card_programs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    bin TEXT NOT NULL CHECK (bin ~ '^[0-9]{6,8}$'),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'SUSPENDED', 'CLOSED')),
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE cards (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    program_id UUID NOT NULL REFERENCES card_programs(id),
    party_id UUID NOT NULL REFERENCES parties(id),
    ledger_account_id UUID NOT NULL REFERENCES ledger_accounts(id),
    bin TEXT NOT NULL CHECK (bin ~ '^[0-9]{6,8}$'),
    last4 TEXT NOT NULL CHECK (last4 ~ '^[0-9]{4}$'),
    token_ref TEXT NOT NULL UNIQUE,
    status card_status NOT NULL DEFAULT 'PENDING',
    controls JSONB NOT NULL DEFAULT '{}'::jsonb,
    expiry_month INTEGER CHECK (expiry_month BETWEEN 1 AND 12),
    expiry_year INTEGER,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_cards_party ON cards(party_id);
CREATE INDEX idx_cards_program ON cards(program_id);
CREATE INDEX idx_cards_ledger_account ON cards(ledger_account_id);
