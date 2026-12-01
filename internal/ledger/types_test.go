package ledger

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
)

func TestValidateJournalBalanced(t *testing.T) {
	amount := decimal.NewFromInt(100)
	postings := []Posting{
		{AccountID: "cash", AssetCode: "KES", Amount: amount, Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: "revenue", AssetCode: "KES", Amount: amount, Direction: PostingDirectionCredit, Sequence: 2},
	}

	if err := ValidateJournal(postings); err != nil {
		t.Fatalf("expected balanced journal, got %v", err)
	}
}

func TestValidateJournalRejectsUnbalanced(t *testing.T) {
	postings := []Posting{
		{AccountID: "cash", AssetCode: "KES", Amount: decimal.NewFromInt(100), Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: "revenue", AssetCode: "KES", Amount: decimal.NewFromInt(99), Direction: PostingDirectionCredit, Sequence: 2},
	}

	if err := ValidateJournal(postings); !errors.Is(err, ErrUnbalancedJournal) {
		t.Fatalf("expected ErrUnbalancedJournal, got %v", err)
	}
}

func TestValidateJournalRejectsMixedAssetImbalance(t *testing.T) {
	amount := decimal.NewFromInt(100)
	postings := []Posting{
		{AccountID: "cash-kes", AssetCode: "KES", Amount: amount, Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: "cash-usd", AssetCode: "USD", Amount: amount, Direction: PostingDirectionCredit, Sequence: 2},
	}

	if err := ValidateJournal(postings); !errors.Is(err, ErrUnbalancedJournal) {
		t.Fatalf("expected ErrUnbalancedJournal, got %v", err)
	}
}
