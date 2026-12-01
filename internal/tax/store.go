package tax

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"
)

var (
	ErrNotFound            = errors.New("tax resource not found")
	ErrConflict            = errors.New("tax resource conflict")
	ErrIdempotencyConflict = errors.New("tax idempotency key was used with a different calculation")
)

type PackageRecord struct {
	ID            string     `json:"id"`
	Package       string     `json:"package"`
	Version       string     `json:"version"`
	Jurisdiction  string     `json:"jurisdiction"`
	EffectiveFrom time.Time  `json:"effective_from"`
	EffectiveTo   *time.Time `json:"effective_to,omitempty"`
	Checksum      string     `json:"checksum"`
	Payload       string     `json:"payload"`
	SourceFile    string     `json:"source_file,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type CalculationLineRecord struct {
	ID                 string             `json:"id"`
	CalculationID      string             `json:"calculation_id"`
	Sequence           int32              `json:"sequence"`
	RuleID             string             `json:"rule_id"`
	PackageRecordID    string             `json:"package_record_id"`
	PackageID          string             `json:"package_id"`
	PackageVersion     string             `json:"package_version"`
	PackageChecksum    string             `json:"package_checksum"`
	TaxType            TaxType            `json:"tax_type"`
	Classification     string             `json:"classification"`
	Rate               decimal.Decimal    `json:"rate"`
	TaxableBase        decimal.Decimal    `json:"taxable_base"`
	Amount             decimal.Decimal    `json:"amount"`
	LiabilityDirection LiabilityDirection `json:"liability_direction"`
	RemittanceTarget   string             `json:"remittance_target,omitempty"`
	Trace              map[string]any     `json:"trace,omitempty"`
	CreatedAt          time.Time          `json:"created_at"`
}

type StoredCalculation struct {
	ID             string                  `json:"id"`
	IdempotencyKey string                  `json:"idempotency_key"`
	MerchantID     string                  `json:"merchant_id,omitempty"`
	FeeNature      FeeNature               `json:"fee_nature"`
	Currency       string                  `json:"currency"`
	OccurredAt     time.Time               `json:"occurred_at"`
	InputChecksum  string                  `json:"input_checksum"`
	OutputChecksum string                  `json:"output_checksum"`
	Input          Context                 `json:"input"`
	Calculation    Calculation             `json:"calculation"`
	Lines          []CalculationLineRecord `json:"lines"`
	CreatedAt      time.Time               `json:"created_at"`
}

type SQLStore struct {
	db *bun.DB
}

func NewSQLStore(db *bun.DB) *SQLStore {
	return &SQLStore{db: db}
}

func (s *SQLStore) RegisterPackages(ctx context.Context, packages []RulePackage) error {
	return s.db.RunInTx(ctx, nil, func(txCtx context.Context, tx bun.Tx) error {
		for _, pkg := range packages {
			if _, err := registerPackage(txCtx, tx, pkg); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *SQLStore) RegisterPackage(ctx context.Context, pkg RulePackage) (PackageRecord, error) {
	return registerPackage(ctx, s.db, pkg)
}

func registerPackage(ctx context.Context, conn bun.IConn, pkg RulePackage) (PackageRecord, error) {
	if err := ValidateRulePackage(pkg); err != nil {
		return PackageRecord{}, err
	}
	if len(pkg.Payload) == 0 || RulePackageChecksum(pkg.Payload) != pkg.Checksum {
		return PackageRecord{}, fmt.Errorf("%w: payload does not match checksum", ErrInvalidPackage)
	}

	row := conn.QueryRowContext(ctx, `
		INSERT INTO tax_packages (package, version, jurisdiction, effective_from, effective_to, checksum, payload, source_file)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (package, version) DO NOTHING
		RETURNING `+packageColumns,
		pkg.Package,
		pkg.Version,
		pkg.Jurisdiction,
		pkg.EffectiveFrom.UTC(),
		nullableTime(pkg.EffectiveTo),
		pkg.Checksum,
		string(pkg.Payload),
		nullableString(pkg.SourceFile),
	)
	record, err := scanPackageRecord(row)
	if err == nil {
		return record, nil
	}
	if err == sql.ErrNoRows {
		existing, lookupErr := getPackageByIdentity(ctx, conn, pkg.Package, pkg.Version)
		if lookupErr != nil {
			return PackageRecord{}, lookupErr
		}
		if existing.Checksum != pkg.Checksum {
			return PackageRecord{}, fmt.Errorf("%w: package %s version %s already exists with a different checksum", ErrConflict, pkg.Package, pkg.Version)
		}
		return existing, nil
	}
	if isUniqueViolation(err) {
		return PackageRecord{}, fmt.Errorf("%w: package checksum %s is already registered", ErrConflict, pkg.Checksum)
	}
	return PackageRecord{}, fmt.Errorf("register tax package %s@%s: %w", pkg.Package, pkg.Version, err)
}

func (s *SQLStore) SaveCalculation(ctx context.Context, idempotencyKey string, input Context, calculation Calculation) (StoredCalculation, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return StoredCalculation{}, fmt.Errorf("%w: idempotency key is required", ErrInvalidCalculation)
	}
	if err := ValidateContext(input); err != nil {
		return StoredCalculation{}, err
	}
	inputChecksum, err := ContextChecksum(input)
	if err != nil {
		return StoredCalculation{}, err
	}
	if calculation.InputChecksum != inputChecksum {
		return StoredCalculation{}, fmt.Errorf("%w: calculation input checksum does not match input", ErrInvalidCalculation)
	}
	if err := ValidateCalculation(input, calculation); err != nil {
		return StoredCalculation{}, err
	}

	inputJSON, err := json.Marshal(input)
	if err != nil {
		return StoredCalculation{}, fmt.Errorf("marshal tax input: %w", err)
	}
	outputJSON, err := json.Marshal(calculation)
	if err != nil {
		return StoredCalculation{}, fmt.Errorf("marshal tax calculation: %w", err)
	}
	outputSum := sha256.Sum256(outputJSON)
	outputHash := hex.EncodeToString(outputSum[:])

	var stored StoredCalculation
	err = s.db.RunInTx(ctx, nil, func(txCtx context.Context, tx bun.Tx) error {
		var err error
		stored, err = saveCalculationTx(txCtx, tx, idempotencyKey, input, calculation, string(inputJSON), string(outputJSON), outputHash)
		return err
	})
	if err != nil {
		return StoredCalculation{}, err
	}
	return stored, nil
}

func saveCalculationTx(ctx context.Context, tx bun.Tx, idempotencyKey string, input Context, calculation Calculation, inputJSON, outputJSON, outputHash string) (StoredCalculation, error) {
	row := tx.QueryRowContext(ctx, `
		INSERT INTO tax_calculations (idempotency_key, merchant_id, fee_nature, currency, occurred_at, input_hash, output_hash, input, output, evaluator)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING `+calculationColumns,
		idempotencyKey,
		nullableString(input.MerchantID),
		string(input.FeeNature),
		input.Currency,
		input.OccurredAt.UTC(),
		calculation.InputChecksum,
		outputHash,
		inputJSON,
		outputJSON,
		calculation.Evaluator,
	)
	stored, err := scanStoredCalculation(row)
	if err == sql.ErrNoRows {
		existing, lookupErr := getCalculationByKey(ctx, tx, idempotencyKey)
		if lookupErr != nil {
			return StoredCalculation{}, lookupErr
		}
		if existing.InputChecksum != calculation.InputChecksum || existing.OutputChecksum != outputHash || existing.Calculation.Evaluator != calculation.Evaluator {
			return StoredCalculation{}, fmt.Errorf("%w: %s", ErrIdempotencyConflict, idempotencyKey)
		}
		return existing, nil
	}
	if err != nil {
		return StoredCalculation{}, fmt.Errorf("insert tax calculation: %w", err)
	}

	for index, item := range calculation.Items {
		packageRecordID, err := packageIDByChecksum(ctx, tx, item.PackageChecksum)
		if err != nil {
			return StoredCalculation{}, err
		}
		traceJSON, err := json.Marshal(item.Trace)
		if err != nil {
			return StoredCalculation{}, fmt.Errorf("marshal tax line trace: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO tax_calculation_lines (
				calculation_id, sequence, rule_id, package_id, package_code, package_version, package_checksum,
				tax_type, classification, rate, taxable_base, amount, liability_direction, remittance_target, trace
			)
			VALUES (?::uuid, ?, ?, ?::uuid, ?, ?, ?, ?, ?, ?, ?, ?, ?::tax_liability_direction, ?, ?::jsonb)`,
			stored.ID,
			index+1,
			item.RuleID,
			packageRecordID,
			item.PackageID,
			item.PackageVersion,
			item.PackageChecksum,
			string(item.TaxType),
			item.Classification,
			item.Rate,
			item.TaxableBase,
			item.Amount,
			string(item.LiabilityDirection),
			nullableString(item.RemittanceTarget),
			string(traceJSON),
		); err != nil {
			return StoredCalculation{}, fmt.Errorf("insert tax calculation line %d: %w", index+1, err)
		}
	}
	return getCalculation(ctx, tx, stored.ID)
}

func (s *SQLStore) GetCalculation(ctx context.Context, calculationID string) (StoredCalculation, error) {
	if _, err := uuid.Parse(calculationID); err != nil {
		return StoredCalculation{}, fmt.Errorf("%w: calculation id must be a UUID", ErrInvalidCalculation)
	}
	return getCalculation(ctx, s.db, calculationID)
}

func getCalculation(ctx context.Context, conn bun.IConn, calculationID string) (StoredCalculation, error) {
	stored, err := scanStoredCalculation(conn.QueryRowContext(ctx, `SELECT `+calculationColumns+` FROM tax_calculations WHERE id = ?::uuid`, calculationID))
	if err == sql.ErrNoRows {
		return StoredCalculation{}, fmt.Errorf("%w: tax calculation %s", ErrNotFound, calculationID)
	}
	if err != nil {
		return StoredCalculation{}, err
	}
	lines, err := getCalculationLines(ctx, conn, stored.ID)
	if err != nil {
		return StoredCalculation{}, err
	}
	stored.Lines = lines
	return stored, nil
}

func getCalculationByKey(ctx context.Context, conn bun.IConn, key string) (StoredCalculation, error) {
	stored, err := scanStoredCalculation(conn.QueryRowContext(ctx, `SELECT `+calculationColumns+` FROM tax_calculations WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return StoredCalculation{}, fmt.Errorf("%w: tax calculation key %s", ErrNotFound, key)
	}
	if err != nil {
		return StoredCalculation{}, err
	}
	lines, err := getCalculationLines(ctx, conn, stored.ID)
	if err != nil {
		return StoredCalculation{}, err
	}
	stored.Lines = lines
	return stored, nil
}

func getCalculationLines(ctx context.Context, conn bun.IConn, calculationID string) ([]CalculationLineRecord, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+calculationLineColumns+` FROM tax_calculation_lines WHERE calculation_id = ?::uuid ORDER BY sequence`, calculationID)
	if err != nil {
		return nil, fmt.Errorf("query tax calculation lines: %w", err)
	}
	defer rows.Close()

	lines := make([]CalculationLineRecord, 0)
	for rows.Next() {
		line, err := scanCalculationLine(rows)
		if err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scan tax calculation lines: %w", err)
	}
	return lines, nil
}

func packageIDByChecksum(ctx context.Context, conn bun.IConn, checksum string) (string, error) {
	var id string
	err := conn.QueryRowContext(ctx, `SELECT id::text FROM tax_packages WHERE checksum = ?`, checksum).Scan(&id)
	if err == sql.ErrNoRows {
		return "", fmt.Errorf("%w: tax package checksum %s is not registered", ErrInvalidCalculation, checksum)
	}
	if err != nil {
		return "", fmt.Errorf("lookup tax package checksum %s: %w", checksum, err)
	}
	return id, nil
}

func getPackageByIdentity(ctx context.Context, conn bun.IConn, packageCode, version string) (PackageRecord, error) {
	record, err := scanPackageRecord(conn.QueryRowContext(ctx, `SELECT `+packageColumns+` FROM tax_packages WHERE package = ? AND version = ?`, packageCode, version))
	if err == sql.ErrNoRows {
		return PackageRecord{}, fmt.Errorf("%w: tax package %s version %s", ErrNotFound, packageCode, version)
	}
	return record, err
}

const packageColumns = "id::text, package, version, jurisdiction, effective_from, effective_to, checksum, payload, COALESCE(source_file, ''), created_at"
const calculationColumns = "id::text, COALESCE(idempotency_key, ''), COALESCE(merchant_id, ''), fee_nature, currency, occurred_at, input_hash, output_hash, input, output, created_at"
const calculationLineColumns = "id::text, calculation_id::text, sequence, rule_id, COALESCE(package_id::text, ''), package_code, package_version, package_checksum, tax_type, classification, rate, taxable_base, amount, liability_direction, COALESCE(remittance_target, ''), trace, created_at"

func scanPackageRecord(row interface{ Scan(...any) error }) (PackageRecord, error) {
	var record PackageRecord
	var effectiveTo sql.NullTime
	if err := row.Scan(
		&record.ID,
		&record.Package,
		&record.Version,
		&record.Jurisdiction,
		&record.EffectiveFrom,
		&effectiveTo,
		&record.Checksum,
		&record.Payload,
		&record.SourceFile,
		&record.CreatedAt,
	); err != nil {
		return PackageRecord{}, err
	}
	if effectiveTo.Valid {
		value := effectiveTo.Time
		record.EffectiveTo = &value
	}
	return record, nil
}

func scanStoredCalculation(row interface{ Scan(...any) error }) (StoredCalculation, error) {
	var stored StoredCalculation
	var feeNature string
	var inputBytes, outputBytes []byte
	if err := row.Scan(
		&stored.ID,
		&stored.IdempotencyKey,
		&stored.MerchantID,
		&feeNature,
		&stored.Currency,
		&stored.OccurredAt,
		&stored.InputChecksum,
		&stored.OutputChecksum,
		&inputBytes,
		&outputBytes,
		&stored.CreatedAt,
	); err != nil {
		return StoredCalculation{}, err
	}
	if err := json.Unmarshal(inputBytes, &stored.Input); err != nil {
		return StoredCalculation{}, fmt.Errorf("unmarshal tax input: %w", err)
	}
	if err := json.Unmarshal(outputBytes, &stored.Calculation); err != nil {
		return StoredCalculation{}, fmt.Errorf("unmarshal tax calculation: %w", err)
	}
	stored.FeeNature = FeeNature(feeNature)
	return stored, nil
}

func scanCalculationLine(row interface{ Scan(...any) error }) (CalculationLineRecord, error) {
	var line CalculationLineRecord
	var taxType, direction string
	var traceBytes []byte
	if err := row.Scan(
		&line.ID,
		&line.CalculationID,
		&line.Sequence,
		&line.RuleID,
		&line.PackageRecordID,
		&line.PackageID,
		&line.PackageVersion,
		&line.PackageChecksum,
		&taxType,
		&line.Classification,
		&line.Rate,
		&line.TaxableBase,
		&line.Amount,
		&direction,
		&line.RemittanceTarget,
		&traceBytes,
		&line.CreatedAt,
	); err != nil {
		return CalculationLineRecord{}, err
	}
	line.TaxType = TaxType(taxType)
	line.LiabilityDirection = LiabilityDirection(direction)
	if len(traceBytes) > 0 {
		if err := json.Unmarshal(traceBytes, &line.Trace); err != nil {
			return CalculationLineRecord{}, fmt.Errorf("unmarshal tax line trace: %w", err)
		}
	}
	return line, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}

func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}
