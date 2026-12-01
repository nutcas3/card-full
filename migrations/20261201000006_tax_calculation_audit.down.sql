DROP TRIGGER IF EXISTS tax_calculation_lines_no_delete ON tax_calculation_lines;
DROP TRIGGER IF EXISTS tax_calculation_lines_no_update ON tax_calculation_lines;
DROP TRIGGER IF EXISTS tax_calculations_no_delete ON tax_calculations;
DROP TRIGGER IF EXISTS tax_calculations_no_update ON tax_calculations;
DROP FUNCTION IF EXISTS prevent_tax_history_mutation();

DROP TABLE IF EXISTS tax_calculation_lines;
DROP TABLE IF EXISTS tax_calculations;
DROP TABLE IF EXISTS tax_packages;
DROP TYPE IF EXISTS tax_liability_direction;
