ALTER TABLE tax_calculations
    ADD COLUMN output_hash TEXT;

UPDATE tax_calculations
SET output_hash = encode(digest(output::text, 'sha256'), 'hex')
WHERE output_hash IS NULL;

ALTER TABLE tax_calculations
    ALTER COLUMN output_hash SET NOT NULL,
    ADD CHECK (char_length(output_hash) = 64);

CREATE INDEX idx_tax_calculations_output_hash ON tax_calculations(output_hash);
