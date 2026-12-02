DROP TRIGGER IF EXISTS invoice_lines_immutable_after_finalize ON invoice_lines;
DROP FUNCTION IF EXISTS enforce_finalized_invoice_immutability;
DROP TABLE IF EXISTS credit_notes;
DROP TABLE IF EXISTS invoice_lines;
DROP TABLE IF EXISTS invoices;
DROP TABLE IF EXISTS invoice_sequences;
DROP TYPE IF EXISTS credit_note_status;
DROP TYPE IF EXISTS invoice_status;
