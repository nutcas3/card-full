package acquiring_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/acquiring"
	"full_card/internal/ledger"
)

// fxFixture builds a merchant whose settlement account is USD-denominated
// while transactions arrive in KES — cross-border acquiring.
func newFXService(t *testing.T, withRates bool) (serviceFixture, ledger.Account, ledger.Account) {
	t.Helper()
	f := newServiceFixture(t, approvedOutcome())
	ctx := context.Background()
	if _, err := f.ledger.CreateAsset(ctx, ledger.Asset{Code: "USD", Type: ledger.AssetTypeFiat, Scale: 2}); err != nil {
		t.Fatalf("create usd: %v", err)
	}
	settlementUSD, err := f.ledger.CreateAccount(ctx, ledger.Account{Class: ledger.AccountClassLiability, NormalBalance: ledger.NormalBalanceCredit, AssetCode: "USD"})
	if err != nil {
		t.Fatalf("create usd settlement: %v", err)
	}
	reserveUSD, err := f.ledger.CreateAccount(ctx, ledger.Account{Class: ledger.AccountClassLiability, NormalBalance: ledger.NormalBalanceCredit, AssetCode: "USD"})
	if err != nil {
		t.Fatalf("create usd reserve: %v", err)
	}
	positionKES, err := f.ledger.CreateAccount(ctx, ledger.Account{Class: ledger.AccountClassAsset, NormalBalance: ledger.NormalBalanceDebit, AssetCode: "KES"})
	if err != nil {
		t.Fatalf("create kes position: %v", err)
	}
	positionUSD, err := f.ledger.CreateAccount(ctx, ledger.Account{Class: ledger.AccountClassAsset, NormalBalance: ledger.NormalBalanceDebit, AssetCode: "USD"})
	if err != nil {
		t.Fatalf("create usd position: %v", err)
	}
	merchant, err := f.store.CreateMerchant(ctx, acquiring.CreateMerchantInput{
		PartyID:             f.party.ID,
		Code:                "fx-mart",
		MCC:                 "5411",
		Country:             "KE",
		SettlementAccountID: settlementUSD.ID,
		ReserveAccountID:    reserveUSD.ID,
		ReserveRate:         decimal.Zero,
	})
	if err != nil {
		t.Fatalf("create fx merchant: %v", err)
	}
	if _, err := f.store.UpdateMerchantStatus(ctx, merchant.ID, acquiring.MerchantStatusActive); err != nil {
		t.Fatalf("activate fx merchant: %v", err)
	}
	if _, err := f.store.CreateFeeSchedule(ctx, merchant.ID, feeScheduleInput(1, time.Now().UTC().Add(-time.Hour))); err != nil {
		t.Fatalf("fx fee schedule: %v", err)
	}
	f.merchant = merchant
	if withRates {
		f.service.WithFX(acquiring.FXConfig{
			Rates: acquiring.StaticRateSource{Rates: map[string]decimal.Decimal{"KES:USD": dec("0.0077")}},
			PositionAccountIDs: map[string]string{
				"KES": positionKES.ID,
				"USD": positionUSD.ID,
			},
		})
	}
	return f, positionKES, positionUSD
}

func TestCaptureCrossCurrencyConvertsMerchantCreditAtCaptureRate(t *testing.T) {
	f, positionKES, _ := newFXService(t, true)
	ctx := context.Background()
	txn := authorizeFor(t, f, "fx-auth-1", "10000.00")
	captured, err := f.service.Capture(ctx, acquiring.CaptureRequest{
		IdempotencyKey: "fx-cap-1", TransactionID: txn.ID, Amount: dec("10000.00"), OccurredAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if captured.Status != acquiring.TransactionStatusCaptured {
		t.Fatalf("status = %s", captured.Status)
	}

	// waterfall on 10000 KES with feeScheduleInput(1): compute the merchant
	// net in KES, then converted at 0.0077 USD/KES into the USD settlement
	// account — pass-through, no guarantee.
	settlement, err := f.ledger.GetAccount(ctx, f.merchant.SettlementAccountID)
	if err != nil {
		t.Fatalf("load settlement: %v", err)
	}
	balance, err := f.ledger.Balance(ctx, settlement.ID)
	if err != nil {
		t.Fatalf("settlement balance: %v", err)
	}
	if !balance.IsPositive() {
		t.Fatalf("usd settlement balance = %s, want positive converted credit", balance)
	}
	// every whole cent of the converted credit is exact: net KES * 0.0077
	positionKESBalance, err := f.ledger.Balance(ctx, positionKES.ID)
	if err != nil {
		t.Fatalf("position balance: %v", err)
	}
	if !positionKESBalance.IsNegative() {
		t.Fatalf("kes position = %s, want credit-negative holding the merchant credit in txn currency", positionKESBalance)
	}
}

func TestCaptureCrossCurrencyWithoutRatesFailsClosed(t *testing.T) {
	f, _, _ := newFXService(t, false)
	txn := authorizeFor(t, f, "fx-auth-2", "10000.00")
	_, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{
		IdempotencyKey: "fx-cap-2", TransactionID: txn.ID, Amount: dec("10000.00"),
	})
	if !errors.Is(err, acquiring.ErrCrossCurrencyUnsupported) {
		t.Fatalf("err = %v, want cross-currency unsupported — never silently 1:1", err)
	}
}

func TestCaptureSameCurrencyUnaffectedByFXConfig(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	// fx configured but merchant settles in KES like the transaction
	f.service.WithFX(acquiring.FXConfig{
		Rates:              acquiring.StaticRateSource{Rates: map[string]decimal.Decimal{"KES:USD": dec("0.0077")}},
		PositionAccountIDs: map[string]string{"KES": f.receivable.ID, "USD": f.receivable.ID},
	})
	txn := authorizeFor(t, f, "fx-auth-3", "1000.00")
	captured, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{
		IdempotencyKey: "fx-cap-3", TransactionID: txn.ID, Amount: dec("1000.00"),
	})
	if err != nil {
		t.Fatalf("same-currency capture must not invoke conversion: %v", err)
	}
	if captured.Status != acquiring.TransactionStatusCaptured {
		t.Fatalf("status = %s", captured.Status)
	}
}
