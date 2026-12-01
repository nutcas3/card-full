package tax_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/database"
	"full_card/internal/tax"
	"full_card/internal/testutil"
)

func newTestTaxStore(t *testing.T) (*tax.SQLStore, database.Service) {
	t.Helper()

	db := database.NewWithDSN(testutil.StartPostgres(t))
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	if err := database.RunMigrations(context.Background(), db, "../../migrations"); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	return tax.NewSQLStore(db.DB()), db
}

func storeTestContext(feeNature tax.FeeNature, amount string) tax.Context {
	return tax.Context{
		MerchantID:        "merchant-1",
		ProviderCountry:   "KE",
		MerchantCountry:   "KE",
		IssuerCountry:     "KE",
		AcquirerCountry:   "KE",
		CardholderCountry: "KE",
		MerchantResident:  true,
		AcquirerResident:  true,
		FeeNature:         feeNature,
		Amount:            decimal.RequireFromString(amount),
		AmountScale:       2,
		Currency:          "KES",
		OccurredAt:        time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC),
	}
}

func calculateFixtureTax(t *testing.T, input tax.Context) tax.Calculation {
	t.Helper()
	engine, err := tax.NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}
	calculation, err := engine.Calculate(context.Background(), input)
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}
	return calculation
}

func registerFixturePackages(t *testing.T, store *tax.SQLStore) []tax.RulePackage {
	t.Helper()
	packages, err := tax.LoadRulePackages("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("load packages: %v", err)
	}
	if err := store.RegisterPackages(context.Background(), packages); err != nil {
		t.Fatalf("register packages: %v", err)
	}
	return packages
}

func TestSQLStoreRegisterPackageIsIdempotent(t *testing.T) {
	store, _ := newTestTaxStore(t)
	packages := registerFixturePackages(t, store)
	if len(packages) != 1 {
		t.Fatalf("expected one fixture package, got %d", len(packages))
	}

	first, err := store.RegisterPackage(context.Background(), packages[0])
	if err != nil {
		t.Fatalf("register package: %v", err)
	}
	second, err := store.RegisterPackage(context.Background(), packages[0])
	if err != nil {
		t.Fatalf("re-register package: %v", err)
	}
	if first.ID != second.ID || first.Checksum != packages[0].Checksum || first.Payload != string(packages[0].Payload) {
		t.Fatalf("unexpected package records: %+v %+v", first, second)
	}
}

func TestSQLStoreRegisterPackageRejectsModifiedVersion(t *testing.T) {
	store, _ := newTestTaxStore(t)
	packages := registerFixturePackages(t, store)
	original := packages[0]

	modifiedPayload := strings.Replace(string(original.Payload), `rate: "0.16"`, `rate: "0.17"`, 1)
	modified, err := tax.ParseRulePackage([]byte(modifiedPayload), "modified.yaml")
	if err != nil {
		t.Fatalf("parse modified package: %v", err)
	}
	if _, err := store.RegisterPackage(context.Background(), modified); !errors.Is(err, tax.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
}

func TestSQLStoreSaveAndReplayCalculation(t *testing.T) {
	store, _ := newTestTaxStore(t)
	registerFixturePackages(t, store)
	input := storeTestContext(tax.FeeNatureGatewayFee, "100.00")
	calculation := calculateFixtureTax(t, input)

	stored, err := store.SaveCalculation(context.Background(), "tax-calculation-1", input, calculation)
	if err != nil {
		t.Fatalf("save calculation: %v", err)
	}
	if stored.ID == "" || stored.InputChecksum != calculation.InputChecksum || len(stored.OutputChecksum) != 64 || len(stored.Lines) != 1 {
		t.Fatalf("unexpected stored calculation: %+v", stored)
	}
	line := stored.Lines[0]
	if line.RuleID != "ke.gateway-fee.vat.standard" || line.PackageRecordID == "" || !line.Amount.Equal(decimal.NewFromInt(16)) {
		t.Fatalf("unexpected stored line: %+v", line)
	}
	if stored.Input.MerchantID != input.MerchantID || len(stored.Calculation.Trace) != len(calculation.Trace) {
		t.Fatalf("expected input/output audit round-trip, got %+v", stored)
	}

	replay, err := store.SaveCalculation(context.Background(), "tax-calculation-1", input, calculation)
	if err != nil {
		t.Fatalf("replay calculation: %v", err)
	}
	if replay.ID != stored.ID {
		t.Fatalf("expected replay to return %s, got %s", stored.ID, replay.ID)
	}
}

func TestSQLStoreSaveCalculationRejectsIdempotencyConflict(t *testing.T) {
	store, _ := newTestTaxStore(t)
	registerFixturePackages(t, store)
	input := storeTestContext(tax.FeeNatureGatewayFee, "100.00")
	calculation := calculateFixtureTax(t, input)
	if _, err := store.SaveCalculation(context.Background(), "tax-calculation-1", input, calculation); err != nil {
		t.Fatalf("save calculation: %v", err)
	}

	input.Amount = decimal.NewFromInt(101)
	changed := calculateFixtureTax(t, input)
	if _, err := store.SaveCalculation(context.Background(), "tax-calculation-1", input, changed); !errors.Is(err, tax.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
}

func TestSQLStoreSaveCalculationRejectsTamperedOutputReplay(t *testing.T) {
	store, _ := newTestTaxStore(t)
	registerFixturePackages(t, store)
	input := storeTestContext(tax.FeeNatureGatewayFee, "100.00")
	calculation := calculateFixtureTax(t, input)
	if _, err := store.SaveCalculation(context.Background(), "tax-calculation-1", input, calculation); err != nil {
		t.Fatalf("save calculation: %v", err)
	}

	calculation.Items[0].Amount = decimal.NewFromInt(15)
	if _, err := store.SaveCalculation(context.Background(), "tax-calculation-1", input, calculation); !errors.Is(err, tax.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
}

func TestSQLStoreSaveCalculationRequiresRegisteredPackage(t *testing.T) {
	store, db := newTestTaxStore(t)
	input := storeTestContext(tax.FeeNatureGatewayFee, "100.00")
	calculation := calculateFixtureTax(t, input)

	if _, err := store.SaveCalculation(context.Background(), "tax-calculation-1", input, calculation); !errors.Is(err, tax.ErrInvalidCalculation) {
		t.Fatalf("expected ErrInvalidCalculation, got %v", err)
	}
	var count int
	if err := db.DB().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM tax_calculations`).Scan(&count); err != nil {
		t.Fatalf("count calculations: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected calculation insert to roll back, found %d rows", count)
	}
}

func TestSQLStoreCalculationHistoryIsImmutable(t *testing.T) {
	store, db := newTestTaxStore(t)
	registerFixturePackages(t, store)
	input := storeTestContext(tax.FeeNatureGatewayFee, "100.00")
	calculation := calculateFixtureTax(t, input)
	stored, err := store.SaveCalculation(context.Background(), "tax-calculation-1", input, calculation)
	if err != nil {
		t.Fatalf("save calculation: %v", err)
	}

	if _, err := db.DB().ExecContext(context.Background(), `UPDATE tax_calculations SET currency = 'USD' WHERE id = ?::uuid`, stored.ID); err == nil {
		t.Fatal("expected tax calculation update to be rejected")
	}
	if _, err := db.DB().ExecContext(context.Background(), `DELETE FROM tax_calculation_lines WHERE calculation_id = ?::uuid`, stored.ID); err == nil {
		t.Fatal("expected tax calculation line delete to be rejected")
	}
}
