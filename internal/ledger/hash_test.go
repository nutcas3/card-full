package ledger

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestJournalRequestHashIsDeterministicAcrossPostingOrder(t *testing.T) {
	occurredAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	entry := JournalEntry{Type: "TEST", ReferenceType: "test", ReferenceID: "1", OccurredAt: occurredAt}
	amount := decimal.NewFromInt(10)
	first := []Posting{
		{AccountID: "a", AssetCode: "KES", Amount: amount, Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: "b", AssetCode: "KES", Amount: amount, Direction: PostingDirectionCredit, Sequence: 2},
	}
	reordered := []Posting{first[1], first[0]}

	if journalRequestHash(entry, first) != journalRequestHash(entry, reordered) {
		t.Fatal("expected hash to be deterministic across input posting order")
	}
}

func TestJournalRequestHashChangesWithPayload(t *testing.T) {
	entry := JournalEntry{Type: "TEST", OccurredAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	postings := []Posting{
		{AccountID: "a", AssetCode: "KES", Amount: decimal.NewFromInt(10), Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: "b", AssetCode: "KES", Amount: decimal.NewFromInt(10), Direction: PostingDirectionCredit, Sequence: 2},
	}

	changed := append([]Posting(nil), postings...)
	changed[0].Amount = decimal.NewFromInt(11)
	if journalRequestHash(entry, postings) == journalRequestHash(entry, changed) {
		t.Fatal("expected hash to change when posting payload changes")
	}
}

func TestJournalRequestHashChangesWithReversalPayload(t *testing.T) {
	entry := JournalEntry{Type: "REVERSAL", OccurredAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	postings := []Posting{
		{AccountID: "a", AssetCode: "KES", Amount: decimal.NewFromInt(10), Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: "b", AssetCode: "KES", Amount: decimal.NewFromInt(10), Direction: PostingDirectionCredit, Sequence: 2},
	}

	changed := entry
	changed.ReversalReason = "different reason"
	if journalRequestHash(entry, postings) == journalRequestHash(changed, postings) {
		t.Fatal("expected hash to change when reversal reason changes")
	}
}

func TestJournalRequestHashChangesWithMetadata(t *testing.T) {
	entry := JournalEntry{Type: "TEST", OccurredAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	postings := []Posting{
		{AccountID: "a", AssetCode: "KES", Amount: decimal.NewFromInt(10), Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: "b", AssetCode: "KES", Amount: decimal.NewFromInt(10), Direction: PostingDirectionCredit, Sequence: 2},
	}

	changed := entry
	changed.Metadata = map[string]any{"correlation_id": "different"}
	if journalRequestHash(entry, postings) == journalRequestHash(changed, postings) {
		t.Fatal("expected hash to change when metadata changes")
	}
}
