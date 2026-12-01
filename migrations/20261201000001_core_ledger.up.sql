CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TYPE asset_type AS ENUM ('FIAT', 'CRYPTO');
CREATE TYPE ledger_account_class AS ENUM ('ASSET', 'LIABILITY', 'EQUITY', 'REVENUE', 'EXPENSE', 'SUSPENSE');
CREATE TYPE normal_balance_direction AS ENUM ('DEBIT', 'CREDIT');
CREATE TYPE journal_entry_status AS ENUM ('PENDING', 'POSTED', 'REVERSED');
CREATE TYPE posting_direction AS ENUM ('DEBIT', 'CREDIT');

CREATE TABLE assets (
    code TEXT PRIMARY KEY,
    type asset_type NOT NULL,
    scale INTEGER NOT NULL CHECK (scale BETWEEN 0 AND 18),
    chain TEXT,
    network TEXT,
    token_address TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE ledger_accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    class ledger_account_class NOT NULL,
    normal_balance normal_balance_direction NOT NULL,
    owner_type TEXT,
    owner_id TEXT,
    asset_code TEXT NOT NULL REFERENCES assets(code),
    status TEXT NOT NULL DEFAULT 'ACTIVE',
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_ledger_accounts_owner ON ledger_accounts(owner_type, owner_id);
CREATE INDEX idx_ledger_accounts_asset ON ledger_accounts(asset_code);

CREATE TABLE journal_entries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL,
    reference_type TEXT,
    reference_id TEXT,
    status journal_entry_status NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    posted_at TIMESTAMPTZ,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_journal_entries_reference ON journal_entries(reference_type, reference_id);
CREATE INDEX idx_journal_entries_occurred_at ON journal_entries(occurred_at DESC);

CREATE TABLE postings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    journal_entry_id UUID NOT NULL REFERENCES journal_entries(id),
    account_id UUID NOT NULL REFERENCES ledger_accounts(id),
    asset_code TEXT NOT NULL REFERENCES assets(code),
    amount NUMERIC(38, 18) NOT NULL CHECK (amount > 0),
    direction posting_direction NOT NULL,
    sequence INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (journal_entry_id, sequence)
);

CREATE INDEX idx_postings_journal ON postings(journal_entry_id);
CREATE INDEX idx_postings_account_asset ON postings(account_id, asset_code);
