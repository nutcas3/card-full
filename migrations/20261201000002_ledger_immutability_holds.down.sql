DROP TRIGGER IF EXISTS postings_no_delete ON postings;
DROP TRIGGER IF EXISTS postings_no_update ON postings;
DROP TRIGGER IF EXISTS journal_entries_no_delete ON journal_entries;
DROP TRIGGER IF EXISTS journal_entries_no_update ON journal_entries;
DROP FUNCTION IF EXISTS prevent_ledger_history_mutation();

DROP TABLE IF EXISTS ledger_holds;
DROP TYPE IF EXISTS ledger_hold_status;

DROP INDEX IF EXISTS idx_journal_entries_request_hash;
DROP INDEX IF EXISTS idx_journal_entries_single_reversal;

ALTER TABLE journal_entries
    DROP COLUMN IF EXISTS request_hash,
    DROP COLUMN IF EXISTS reversal_reason,
    DROP COLUMN IF EXISTS reverses_journal_entry_id;
