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

func TestValidateJournalRejectsDuplicateSequence(t *testing.T) {
	amount := decimal.NewFromInt(100)
	postings := []Posting{
		{AccountID: "cash", AssetCode: "KES", Amount: amount, Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: "revenue", AssetCode: "KES", Amount: amount, Direction: PostingDirectionCredit, Sequence: 1},
	}

	if err := ValidateJournal(postings); !errors.Is(err, ErrInvalidPosting) {
		t.Fatalf("expected ErrInvalidPosting, got %v", err)
	}
}

func TestValidateAmountScale(t *testing.T) {
	if err := ValidateAmountScale(decimal.New(12300, -4), 2); err != nil {
		t.Fatalf("expected trailing zero precision to fit scale, got %v", err)
	}
	if err := ValidateAmountScale(decimal.New(12345, -4), 2); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("expected ErrInvalidAmount, got %v", err)
	}
}

func TestValidateAsset(t *testing.T) {
	fiat := Asset{Code: "KES", Type: AssetTypeFiat, Scale: 2}
	if err := ValidateAsset(fiat); err != nil {
		t.Fatalf("expected valid fiat asset, got %v", err)
	}

	invalid := fiat
	invalid.Chain = "ethereum"
	if err := ValidateAsset(invalid); !errors.Is(err, ErrInvalidAsset) {
		t.Fatalf("expected ErrInvalidAsset, got %v", err)
	}

	crypto := Asset{Code: "USDC", Type: AssetTypeCrypto, Scale: 6, Chain: "ethereum", Network: "mainnet"}
	if err := ValidateAsset(crypto); err != nil {
		t.Fatalf("expected valid crypto asset, got %v", err)
	}
}

func TestValidateHold(t *testing.T) {
	hold := Hold{AccountID: "account", AssetCode: "KES", Amount: decimal.NewFromInt(10), IdempotencyKey: "hold-1"}
	if err := ValidateHold(hold); err != nil {
		t.Fatalf("expected valid hold, got %v", err)
	}

	hold.Amount = decimal.Zero
	if err := ValidateHold(hold); !errors.Is(err, ErrInvalidHold) {
		t.Fatalf("expected ErrInvalidHold, got %v", err)
	}
}
