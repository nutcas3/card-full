package ledger_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/ledger"
)

func createJournalAccounts(t *testing.T, service *ledger.SQLService) (ledger.Account, ledger.Account) {
	t.Helper()
	createTestAsset(t, service)

	cash, err := service.CreateAccount(context.Background(), ledger.Account{
		Class:         ledger.AccountClassAsset,
		NormalBalance: ledger.NormalBalanceDebit,
		AssetCode:     "KES",
	})
	if err != nil {
		t.Fatalf("create cash account: %v", err)
	}
	revenue, err := service.CreateAccount(context.Background(), ledger.Account{
		Class:         ledger.AccountClassRevenue,
		NormalBalance: ledger.NormalBalanceCredit,
		AssetCode:     "KES",
	})
	if err != nil {
		t.Fatalf("create revenue account: %v", err)
	}
	return cash, revenue
}

func testJournalInput(cashID, revenueID string, amount decimal.Decimal) (ledger.JournalEntry, []ledger.Posting) {
	entry := ledger.JournalEntry{
		IdempotencyKey: "journal-test-1",
		Type:           "TEST_POSTING",
		ReferenceType:  "test",
		ReferenceID:    "1",
		OccurredAt:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Metadata:       map[string]any{"correlation_id": "test-correlation"},
	}
	postings := []ledger.Posting{
		{AccountID: cashID, AssetCode: "KES", Amount: amount, Direction: ledger.PostingDirectionDebit, Sequence: 1},
		{AccountID: revenueID, AssetCode: "KES", Amount: amount, Direction: ledger.PostingDirectionCredit, Sequence: 2},
	}
	return entry, postings
}

func TestSQLServicePostAndGetJournal(t *testing.T) {
	service := newTestSQLService(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.NewFromFloat(100.25))

	posted, err := service.PostJournal(context.Background(), entry, postings)
	if err != nil {
		t.Fatalf("post journal: %v", err)
	}
	if posted.ID == "" || posted.Status != ledger.JournalStatusPosted || posted.PostedAt.IsZero() {
		t.Fatalf("unexpected posted journal: %+v", posted)
	}
	if len(posted.RequestHash) != 64 {
		t.Fatalf("expected request hash, got %q", posted.RequestHash)
	}
	if posted.Metadata["correlation_id"] != "test-correlation" {
		t.Fatalf("expected metadata to round-trip, got %+v", posted.Metadata)
	}

	loaded, loadedPostings, err := service.GetJournal(context.Background(), posted.ID)
	if err != nil {
		t.Fatalf("get journal: %v", err)
	}
	if loaded.IdempotencyKey != entry.IdempotencyKey || len(loadedPostings) != 2 {
		t.Fatalf("unexpected loaded journal/postings: %+v %+v", loaded, loadedPostings)
	}
	if loadedPostings[0].Sequence != 1 || !loadedPostings[0].Amount.Equal(decimal.NewFromFloat(100.25)) {
		t.Fatalf("unexpected first posting: %+v", loadedPostings[0])
	}
}

func TestSQLServicePostJournalIsIdempotent(t *testing.T) {
	service := newTestSQLService(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.NewFromInt(10))

	first, err := service.PostJournal(context.Background(), entry, postings)
	if err != nil {
		t.Fatalf("post journal: %v", err)
	}
	second, err := service.PostJournal(context.Background(), entry, postings)
	if err != nil {
		t.Fatalf("post duplicate journal: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("expected duplicate post to return journal %s, got %s", first.ID, second.ID)
	}
}

func TestSQLServicePostJournalRejectsIdempotencyConflict(t *testing.T) {
	service := newTestSQLService(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.NewFromInt(10))
	if _, err := service.PostJournal(context.Background(), entry, postings); err != nil {
		t.Fatalf("post journal: %v", err)
	}

	postings[0].Amount = decimal.NewFromInt(11)
	postings[1].Amount = decimal.NewFromInt(11)
	if _, err := service.PostJournal(context.Background(), entry, postings); !errors.Is(err, ledger.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
}

func TestSQLServicePostJournalRejectsExcessivePrecision(t *testing.T) {
	service := newTestSQLService(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.New(12345, -4))

	if _, err := service.PostJournal(context.Background(), entry, postings); !errors.Is(err, ledger.ErrInvalidAmount) {
		t.Fatalf("expected ErrInvalidAmount, got %v", err)
	}
}
