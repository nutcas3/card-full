package ledger_test

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"full_card/internal/ledger"
)

func postCashBalance(t *testing.T, service *ledger.SQLService, amount decimal.Decimal) ledger.Account {
	t.Helper()
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, amount)
	if _, err := service.PostJournal(context.Background(), entry, postings); err != nil {
		t.Fatalf("post funding journal: %v", err)
	}
	return cash
}

func testHoldInput(accountID string, amount decimal.Decimal) ledger.Hold {
	return ledger.Hold{
		AccountID:      accountID,
		AssetCode:      "KES",
		Amount:         amount,
		ReferenceType:  "authorization",
		ReferenceID:    "auth-1",
		IdempotencyKey: "hold-test-1",
		Metadata:       map[string]any{"correlation_id": "hold-correlation"},
	}
}

func TestSQLServicePlaceReplayAndReleaseHold(t *testing.T) {
	service := newTestSQLService(t)
	cash := postCashBalance(t, service, decimal.NewFromInt(100))
	input := testHoldInput(cash.ID, decimal.NewFromInt(40))

	hold, err := service.PlaceHold(context.Background(), input)
	if err != nil {
		t.Fatalf("place hold: %v", err)
	}
	if hold.ID == "" || hold.Status != ledger.HoldStatusActive || len(hold.RequestHash) != 64 {
		t.Fatalf("unexpected hold: %+v", hold)
	}
	if hold.Metadata["correlation_id"] != "hold-correlation" {
		t.Fatalf("expected metadata to round-trip, got %+v", hold.Metadata)
	}

	available, err := service.AvailableBalance(context.Background(), cash.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected available balance 60, got %s", available)
	}
	posted, err := service.Balance(context.Background(), cash.ID)
	if err != nil {
		t.Fatalf("posted balance: %v", err)
	}
	if !posted.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("expected posted balance to remain 100, got %s", posted)
	}

	replay, err := service.PlaceHold(context.Background(), input)
	if err != nil {
		t.Fatalf("replay hold: %v", err)
	}
	if replay.ID != hold.ID {
		t.Fatalf("expected hold replay to return %s, got %s", hold.ID, replay.ID)
	}

	released, err := service.ReleaseHold(context.Background(), hold.ID)
	if err != nil {
		t.Fatalf("release hold: %v", err)
	}
	if released.Status != ledger.HoldStatusReleased || released.ReleasedAt == nil {
		t.Fatalf("unexpected released hold: %+v", released)
	}
	available, err = service.AvailableBalance(context.Background(), cash.ID)
	if err != nil {
		t.Fatalf("available balance after release: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("expected available balance 100 after release, got %s", available)
	}
}

func TestSQLServicePlaceHoldRejectsIdempotencyConflict(t *testing.T) {
	service := newTestSQLService(t)
	cash := postCashBalance(t, service, decimal.NewFromInt(100))
	input := testHoldInput(cash.ID, decimal.NewFromInt(40))
	if _, err := service.PlaceHold(context.Background(), input); err != nil {
		t.Fatalf("place hold: %v", err)
	}

	input.Amount = decimal.NewFromInt(41)
	if _, err := service.PlaceHold(context.Background(), input); !errors.Is(err, ledger.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
}

func TestSQLServicePlaceHoldRejectsInsufficientFunds(t *testing.T) {
	service := newTestSQLService(t)
	cash := postCashBalance(t, service, decimal.NewFromInt(100))
	first := testHoldInput(cash.ID, decimal.NewFromInt(70))
	if _, err := service.PlaceHold(context.Background(), first); err != nil {
		t.Fatalf("place first hold: %v", err)
	}

	second := testHoldInput(cash.ID, decimal.NewFromInt(31))
	second.IdempotencyKey = "hold-test-2"
	if _, err := service.PlaceHold(context.Background(), second); !errors.Is(err, ledger.ErrInsufficientFunds) {
		t.Fatalf("expected ErrInsufficientFunds, got %v", err)
	}

	second.Amount = decimal.NewFromInt(30)
	if _, err := service.PlaceHold(context.Background(), second); err != nil {
		t.Fatalf("place second hold: %v", err)
	}
}

func TestSQLServicePlaceHoldRejectsExcessivePrecision(t *testing.T) {
	service := newTestSQLService(t)
	cash := postCashBalance(t, service, decimal.NewFromInt(100))
	input := testHoldInput(cash.ID, decimal.New(12345, -4))

	if _, err := service.PlaceHold(context.Background(), input); !errors.Is(err, ledger.ErrInvalidAmount) {
		t.Fatalf("expected ErrInvalidAmount, got %v", err)
	}
}
