package ledger_test

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"full_card/internal/ledger"
)

func TestSQLServiceBalanceUsesNormalBalanceDirection(t *testing.T) {
	service := newTestSQLService(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.NewFromFloat(100.25))
	if _, err := service.PostJournal(context.Background(), entry, postings); err != nil {
		t.Fatalf("post journal: %v", err)
	}

	cashBalance, err := service.Balance(context.Background(), cash.ID)
	if err != nil {
		t.Fatalf("cash balance: %v", err)
	}
	if !cashBalance.Equal(decimal.NewFromFloat(100.25)) {
		t.Fatalf("expected cash balance 100.25, got %s", cashBalance)
	}

	revenueBalance, err := service.Balance(context.Background(), revenue.ID)
	if err != nil {
		t.Fatalf("revenue balance: %v", err)
	}
	if !revenueBalance.Equal(decimal.NewFromFloat(100.25)) {
		t.Fatalf("expected revenue balance 100.25, got %s", revenueBalance)
	}

	available, err := service.AvailableBalance(context.Background(), cash.ID)
	if err != nil {
		t.Fatalf("cash available balance: %v", err)
	}
	if !available.Equal(cashBalance) {
		t.Fatalf("expected available balance %s, got %s", cashBalance, available)
	}
}

func TestSQLServiceBalanceRejectsUnknownAccount(t *testing.T) {
	service := newTestSQLService(t)
	if _, err := service.Balance(context.Background(), "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
