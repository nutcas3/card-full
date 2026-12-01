package ledger_test

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"full_card/internal/ledger"
)

func TestSQLServiceReverseJournalPostsOffsettingJournal(t *testing.T) {
	service := newTestSQLService(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.NewFromFloat(100.25))
	original, err := service.PostJournal(context.Background(), entry, postings)
	if err != nil {
		t.Fatalf("post journal: %v", err)
	}

	reversal, err := service.ReverseJournal(context.Background(), ledger.ReverseJournalRequest{
		JournalID:      original.ID,
		IdempotencyKey: "reversal-test-1",
		Reason:         "correction",
	})
	if err != nil {
		t.Fatalf("reverse journal: %v", err)
	}
	if reversal.ReversesJournalEntryID != original.ID || reversal.ReversalReason != "correction" {
		t.Fatalf("unexpected reversal journal: %+v", reversal)
	}
	if reversal.Type != original.Type+"_REVERSAL" {
		t.Fatalf("unexpected reversal type %q", reversal.Type)
	}

	_, reversalPostings, err := service.GetJournal(context.Background(), reversal.ID)
	if err != nil {
		t.Fatalf("get reversal journal: %v", err)
	}
	if len(reversalPostings) != 2 {
		t.Fatalf("expected two reversal postings, got %+v", reversalPostings)
	}
	if reversalPostings[0].Direction != ledger.PostingDirectionCredit || reversalPostings[1].Direction != ledger.PostingDirectionDebit {
		t.Fatalf("expected inverted directions, got %+v", reversalPostings)
	}

	cashBalance, err := service.Balance(context.Background(), cash.ID)
	if err != nil {
		t.Fatalf("cash balance: %v", err)
	}
	if !cashBalance.IsZero() {
		t.Fatalf("expected zero cash balance after reversal, got %s", cashBalance)
	}
}

func TestSQLServiceReverseJournalIsIdempotent(t *testing.T) {
	service := newTestSQLService(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.NewFromInt(10))
	original, err := service.PostJournal(context.Background(), entry, postings)
	if err != nil {
		t.Fatalf("post journal: %v", err)
	}
	request := ledger.ReverseJournalRequest{JournalID: original.ID, IdempotencyKey: "reversal-test-1", Reason: "correction"}

	first, err := service.ReverseJournal(context.Background(), request)
	if err != nil {
		t.Fatalf("reverse journal: %v", err)
	}
	second, err := service.ReverseJournal(context.Background(), request)
	if err != nil {
		t.Fatalf("replay reversal: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("expected reversal replay to return %s, got %s", first.ID, second.ID)
	}
}

func TestSQLServiceReverseJournalRejectsSecondReversal(t *testing.T) {
	service := newTestSQLService(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.NewFromInt(10))
	original, err := service.PostJournal(context.Background(), entry, postings)
	if err != nil {
		t.Fatalf("post journal: %v", err)
	}
	if _, err := service.ReverseJournal(context.Background(), ledger.ReverseJournalRequest{
		JournalID:      original.ID,
		IdempotencyKey: "reversal-test-1",
		Reason:         "correction",
	}); err != nil {
		t.Fatalf("reverse journal: %v", err)
	}

	if _, err := service.ReverseJournal(context.Background(), ledger.ReverseJournalRequest{
		JournalID:      original.ID,
		IdempotencyKey: "reversal-test-2",
		Reason:         "second correction",
	}); !errors.Is(err, ledger.ErrJournalAlreadyReversed) {
		t.Fatalf("expected ErrJournalAlreadyReversed, got %v", err)
	}
}

func TestSQLServiceReverseJournalRequiresReason(t *testing.T) {
	service := newTestSQLService(t)
	if _, err := service.ReverseJournal(context.Background(), ledger.ReverseJournalRequest{
		JournalID:      "00000000-0000-0000-0000-000000000000",
		IdempotencyKey: "reversal-test-1",
	}); !errors.Is(err, ledger.ErrInvalidJournal) {
		t.Fatalf("expected ErrInvalidJournal, got %v", err)
	}
}
