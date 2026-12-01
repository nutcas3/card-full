DROP INDEX IF EXISTS idx_tax_calculations_output_hash;

ALTER TABLE tax_calculations
    DROP COLUMN IF EXISTS output_hash;
