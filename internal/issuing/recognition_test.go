package issuing_test

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/database"
	"full_card/internal/issuing"
	"full_card/internal/ledger"
	"full_card/internal/tax"
	"full_card/internal/testutil"
)

type recognitionFixture struct {
	service    *issuing.RecognitionService
	ledger     *ledger.SQLService
	receivable ledger.Account
	revenue    ledger.Account
	vatPayable ledger.Account
	whtAsset   ledger.Account
}

func newRecognitionFixture(t *testing.T) recognitionFixture {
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
	ledgerService := ledger.NewSQLService(db.DB())
	if _, err := ledgerService.CreateAsset(ctx, ledger.Asset{Code: "KES", Type: ledger.AssetTypeFiat, Scale: 2}); err != nil {
		t.Fatalf("create asset: %v", err)
	}
	create := func(class ledger.AccountClass, normal ledger.NormalBalance) ledger.Account {
		account, err := ledgerService.CreateAccount(ctx, ledger.Account{Class: class, NormalBalance: normal, AssetCode: "KES"})
		if err != nil {
			t.Fatalf("create account: %v", err)
		}
		return account
	}

	engine, err := tax.NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create tax engine: %v", err)
	}
	taxStore := tax.NewSQLStore(db.DB())
	packages, err := tax.LoadRulePackages("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("load rule packages: %v", err)
	}
	if err := taxStore.RegisterPackages(ctx, packages); err != nil {
		t.Fatalf("register rule packages: %v", err)
	}

	return recognitionFixture{
		service:    issuing.NewRecognitionService(db.DB(), ledgerService, engine, taxStore),
		ledger:     ledgerService,
		receivable: create(ledger.AccountClassAsset, ledger.NormalBalanceDebit),
		revenue:    create(ledger.AccountClassRevenue, ledger.NormalBalanceCredit),
		vatPayable: create(ledger.AccountClassLiability, ledger.NormalBalanceCredit),
		whtAsset:   create(ledger.AccountClassAsset, ledger.NormalBalanceDebit),
	}
}

func recognitionRequest(f recognitionFixture, key string, feeNature tax.FeeNature, amount string) issuing.FeeRecognitionRequest {
	return issuing.FeeRecognitionRequest{
		IdempotencyKey: key,
		TaxContext: tax.Context{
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
		},
		ReferenceType:             "clearing_record",
		ReferenceID:               "clearing-1",
		ReceivableAccountID:       f.receivable.ID,
		RevenueAccountID:          f.revenue.ID,
		CollectedTaxAccountID:     f.vatPayable.ID,
		WithheldTaxAssetAccountID: f.whtAsset.ID,
	}
}

func TestRecognizeFeeSplitsCollectedVAT(t *testing.T) {
	f := newRecognitionFixture(t)
	result, err := f.service.RecognizeFee(context.Background(), recognitionRequest(f, "rec-1", tax.FeeNatureGatewayFee, "100.00"))
	if err != nil {
		t.Fatalf("recognize fee: %v", err)
	}
	if len(result.Calculation.Items) != 1 || result.Stored.ID == "" || result.Journal.ID == "" {
		t.Fatalf("unexpected recognition result: %+v", result)
	}

	expect := map[string]decimal.Decimal{
		f.receivable.ID: decimal.NewFromInt(116),
		f.revenue.ID:    decimal.NewFromInt(100),
		f.vatPayable.ID: decimal.NewFromInt(16),
	}
	for accountID, expected := range expect {
		balance, err := f.ledger.Balance(context.Background(), accountID)
		if err != nil {
			t.Fatalf("balance: %v", err)
		}
		if !balance.Equal(expected) {
			t.Fatalf("expected account %s balance %s, got %s", accountID, expected, balance)
		}
	}
	whtBalance, err := f.ledger.Balance(context.Background(), f.whtAsset.ID)
	if err != nil {
		t.Fatalf("wht balance: %v", err)
	}
	if !whtBalance.IsZero() {
		t.Fatalf("expected no withholding asset movement, got %s", whtBalance)
	}
}

func TestRecognizeFeeSplitsWithheldTax(t *testing.T) {
	f := newRecognitionFixture(t)
	_, err := f.service.RecognizeFee(context.Background(), recognitionRequest(f, "rec-1", tax.FeeNatureAcquiringMDR, "100.00"))
	if err != nil {
		t.Fatalf("recognize fee: %v", err)
	}

	receivable, err := f.ledger.Balance(context.Background(), f.receivable.ID)
	if err != nil {
		t.Fatalf("receivable balance: %v", err)
	}
	if !receivable.Equal(decimal.NewFromInt(95)) {
		t.Fatalf("expected receivable 95 net of withholding, got %s", receivable)
	}
	whtAsset, err := f.ledger.Balance(context.Background(), f.whtAsset.ID)
	if err != nil {
		t.Fatalf("wht asset balance: %v", err)
	}
	if !whtAsset.Equal(decimal.NewFromInt(5)) {
		t.Fatalf("expected withholding asset 5, got %s", whtAsset)
	}
	revenue, err := f.ledger.Balance(context.Background(), f.revenue.ID)
	if err != nil {
		t.Fatalf("revenue balance: %v", err)
	}
	if !revenue.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("expected gross revenue 100, got %s", revenue)
	}
}

func TestRecognizeFeeReplayIsIdempotent(t *testing.T) {
	f := newRecognitionFixture(t)
	first, err := f.service.RecognizeFee(context.Background(), recognitionRequest(f, "rec-1", tax.FeeNatureGatewayFee, "100.00"))
	if err != nil {
		t.Fatalf("recognize fee: %v", err)
	}
	replay, err := f.service.RecognizeFee(context.Background(), recognitionRequest(f, "rec-1", tax.FeeNatureGatewayFee, "100.00"))
	if err != nil {
		t.Fatalf("replay recognition: %v", err)
	}
	if replay.Journal.ID != first.Journal.ID || replay.Stored.ID != first.Stored.ID {
		t.Fatalf("expected idempotent replay, got %+v vs %+v", replay, first)
	}
	revenue, err := f.ledger.Balance(context.Background(), f.revenue.ID)
	if err != nil {
		t.Fatalf("revenue balance: %v", err)
	}
	if !revenue.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("expected single revenue recognition, got %s", revenue)
	}
}
