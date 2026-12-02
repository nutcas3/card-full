package acquiring_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"full_card/internal/acquiring"
	"full_card/internal/cardholder"
	"full_card/internal/database"
	"full_card/internal/ledger"
	"full_card/internal/testutil"
)

type merchantFixture struct {
	db         database.Service
	store      *acquiring.SQLStore
	party      cardholder.Party
	settlement ledger.Account
	reserve    ledger.Account
}

func newMerchantFixture(t *testing.T) merchantFixture {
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
	ctx := context.Background()
	parties := cardholder.NewSQLStore(db.DB())
	party, err := parties.CreateParty(ctx, cardholder.CreatePartyInput{
		Type: cardholder.PartyTypeMerchant, LegalName: "Example Mart", Country: "KE", Resident: true,
	})
	if err != nil {
		t.Fatalf("create party: %v", err)
	}
	ledgerService := ledger.NewSQLService(db.DB())
	if _, err := ledgerService.CreateAsset(ctx, ledger.Asset{Code: "KES", Type: ledger.AssetTypeFiat, Scale: 2}); err != nil {
		t.Fatalf("create asset: %v", err)
	}
	create := func() ledger.Account {
		account, err := ledgerService.CreateAccount(ctx, ledger.Account{
			Class: ledger.AccountClassLiability, NormalBalance: ledger.NormalBalanceCredit, AssetCode: "KES",
		})
		if err != nil {
			t.Fatalf("create account: %v", err)
		}
		return account
	}
	return merchantFixture{
		db:         db,
		store:      acquiring.NewSQLStore(db.DB()),
		party:      party,
		settlement: create(),
		reserve:    create(),
	}
}

func validMerchantInput(f merchantFixture) acquiring.CreateMerchantInput {
	return acquiring.CreateMerchantInput{
		PartyID:             f.party.ID,
		Code:                "example-mart",
		MCC:                 "5411",
		Country:             "KE",
		SettlementAccountID: f.settlement.ID,
		ReserveAccountID:    f.reserve.ID,
		ReserveRate:         dec("0.10"),
	}
}

func TestSQLStoreCreateAndGetMerchant(t *testing.T) {
	f := newMerchantFixture(t)
	merchant, err := f.store.CreateMerchant(context.Background(), validMerchantInput(f))
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	if merchant.ID == "" || merchant.Status != acquiring.MerchantStatusPending || !merchant.ReserveRate.Equal(dec("0.10")) {
		t.Fatalf("unexpected merchant: %+v", merchant)
	}
	loaded, err := f.store.GetMerchant(context.Background(), merchant.ID)
	if err != nil {
		t.Fatalf("get merchant: %v", err)
	}
	if loaded.Code != "example-mart" || loaded.MCC != "5411" || loaded.SettlementAccountID != f.settlement.ID {
		t.Fatalf("unexpected round-trip: %+v", loaded)
	}
}

func TestSQLStoreMerchantValidationAndConflict(t *testing.T) {
	f := newMerchantFixture(t)
	input := validMerchantInput(f)
	input.MCC = "abc"
	if _, err := f.store.CreateMerchant(context.Background(), input); !errors.Is(err, acquiring.ErrInvalidMerchant) {
		t.Fatalf("expected ErrInvalidMerchant, got %v", err)
	}
	if _, err := f.store.CreateMerchant(context.Background(), validMerchantInput(f)); err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	if _, err := f.store.CreateMerchant(context.Background(), validMerchantInput(f)); !errors.Is(err, acquiring.ErrMerchantConflict) {
		t.Fatalf("expected ErrMerchantConflict for duplicate code, got %v", err)
	}
}

func TestSQLStoreMerchantStatusMachine(t *testing.T) {
	f := newMerchantFixture(t)
	merchant, err := f.store.CreateMerchant(context.Background(), validMerchantInput(f))
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	if _, err := f.store.UpdateMerchantStatus(context.Background(), merchant.ID, acquiring.MerchantStatusSuspended); !errors.Is(err, acquiring.ErrInvalidMerchant) {
		t.Fatalf("expected invalid transition error, got %v", err)
	}
	merchant, err = f.store.UpdateMerchantStatus(context.Background(), merchant.ID, acquiring.MerchantStatusActive)
	if err != nil {
		t.Fatalf("activate: %v", err)
	}
	merchant, err = f.store.UpdateMerchantStatus(context.Background(), merchant.ID, acquiring.MerchantStatusSuspended)
	if err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if merchant.Status != acquiring.MerchantStatusSuspended {
		t.Fatalf("expected SUSPENDED, got %+v", merchant)
	}
}

func feeScheduleInput(version int32, effectiveFrom time.Time) acquiring.CreateFeeScheduleInput {
	return acquiring.CreateFeeScheduleInput{
		Version:         version,
		EffectiveFrom:   effectiveFrom,
		MDRRate:         dec("0.029"),
		FixedFee:        dec("10"),
		InterchangeRate: dec("0.018"),
		SchemeRate:      dec("0.002"),
		GatewayFixed:    dec("5"),
	}
}

func TestSQLStoreFeeScheduleVersioning(t *testing.T) {
	f := newMerchantFixture(t)
	merchant, err := f.store.CreateMerchant(context.Background(), validMerchantInput(f))
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}

	jan := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	jul := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	v1 := feeScheduleInput(1, jan)
	if _, err := f.store.CreateFeeSchedule(context.Background(), merchant.ID, v1); err != nil {
		t.Fatalf("create schedule v1: %v", err)
	}
	v2 := feeScheduleInput(2, jul)
	v2.MDRRate = dec("0.025")
	if _, err := f.store.CreateFeeSchedule(context.Background(), merchant.ID, v2); err != nil {
		t.Fatalf("create schedule v2: %v", err)
	}
	if _, err := f.store.CreateFeeSchedule(context.Background(), merchant.ID, v2); !errors.Is(err, acquiring.ErrMerchantConflict) {
		t.Fatalf("expected version conflict, got %v", err)
	}

	march := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	active, err := f.store.ActiveFeeSchedule(context.Background(), merchant.ID, march)
	if err != nil {
		t.Fatalf("active schedule march: %v", err)
	}
	if active.Version != 1 {
		t.Fatalf("expected v1 in march, got %+v", active)
	}
	active, err = f.store.ActiveFeeSchedule(context.Background(), merchant.ID, jul)
	if err != nil {
		t.Fatalf("active schedule july: %v", err)
	}
	if active.Version != 2 || !active.MDRRate.Equal(dec("0.025")) {
		t.Fatalf("expected v2 in july, got %+v", active)
	}

	if _, err := f.store.ActiveFeeSchedule(context.Background(), merchant.ID, jan.Add(-time.Hour)); !errors.Is(err, acquiring.ErrMerchantNotFound) {
		t.Fatalf("expected no active schedule before effective date, got %v", err)
	}
}

func TestSQLStoreFeeScheduleValidation(t *testing.T) {
	f := newMerchantFixture(t)
	merchant, err := f.store.CreateMerchant(context.Background(), validMerchantInput(f))
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	input := feeScheduleInput(1, time.Now().UTC())
	input.InterchangeRate = dec("0.02")
	input.SchemeRate = dec("0.02")
	// interchange + scheme 0.04 > mdr 0.029
	if _, err := f.store.CreateFeeSchedule(context.Background(), merchant.ID, input); !errors.Is(err, acquiring.ErrInvalidFeeSchedule) {
		t.Fatalf("expected ErrInvalidFeeSchedule, got %v", err)
	}
}

func TestSQLStoreFeeSchedulesAreImmutable(t *testing.T) {
	f := newMerchantFixture(t)
	merchant, err := f.store.CreateMerchant(context.Background(), validMerchantInput(f))
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	if _, err := f.store.CreateFeeSchedule(context.Background(), merchant.ID, feeScheduleInput(1, time.Now().UTC())); err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	if _, err := f.db.DB().ExecContext(context.Background(), `UPDATE merchant_fee_schedules SET mdr_rate = 0.5`); err == nil {
		t.Fatal("expected fee schedule update to be rejected")
	}
	if _, err := f.db.DB().ExecContext(context.Background(), `DELETE FROM merchant_fee_schedules`); err == nil {
		t.Fatal("expected fee schedule delete to be rejected")
	}
}
