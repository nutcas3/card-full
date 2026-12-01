package ledger

import (
	"context"
	"errors"

	"github.com/shopspring/decimal"
)

var ErrNotImplemented = errors.New("ledger service is not implemented yet")

type Service interface {
	PostJournal(ctx context.Context, entry JournalEntry, postings []Posting) error
	ReverseJournal(ctx context.Context, journalID, reason string) error
	Balance(ctx context.Context, accountID string) (decimal.Decimal, error)
	AvailableBalance(ctx context.Context, accountID string) (decimal.Decimal, error)
}

type StarterService struct{}

func (StarterService) PostJournal(context.Context, JournalEntry, []Posting) error {
	return ErrNotImplemented
}

func (StarterService) ReverseJournal(context.Context, string, string) error {
	return ErrNotImplemented
}

func (StarterService) Balance(context.Context, string) (decimal.Decimal, error) {
	return decimal.Zero, ErrNotImplemented
}

func (StarterService) AvailableBalance(context.Context, string) (decimal.Decimal, error) {
	return decimal.Zero, ErrNotImplemented
}
