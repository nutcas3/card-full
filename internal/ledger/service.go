package ledger

import (
	"context"
	"errors"

	"github.com/shopspring/decimal"
)

var (
	ErrNotFound               = errors.New("ledger resource not found")
	ErrConflict               = errors.New("ledger resource conflict")
	ErrIdempotencyConflict    = errors.New("idempotency key was used with a different request")
	ErrInsufficientFunds      = errors.New("insufficient available balance")
	ErrAccountNotActive       = errors.New("ledger account is not active")
	ErrJournalAlreadyReversed = errors.New("journal entry is already reversed")
	ErrInvalidState           = errors.New("invalid ledger state")
)

type ReverseJournalRequest struct {
	JournalID      string
	IdempotencyKey string
	Reason         string
}

type AssetService interface {
	CreateAsset(ctx context.Context, asset Asset) (Asset, error)
	GetAsset(ctx context.Context, code string) (Asset, error)
}

type AccountService interface {
	CreateAccount(ctx context.Context, account Account) (Account, error)
	GetAccount(ctx context.Context, accountID string) (Account, error)
}

type JournalService interface {
	PostJournal(ctx context.Context, entry JournalEntry, postings []Posting) (JournalEntry, error)
	GetJournal(ctx context.Context, journalID string) (JournalEntry, []Posting, error)
	ReverseJournal(ctx context.Context, request ReverseJournalRequest) (JournalEntry, error)
}

type BalanceService interface {
	Balance(ctx context.Context, accountID string) (decimal.Decimal, error)
	AvailableBalance(ctx context.Context, accountID string) (decimal.Decimal, error)
}

type HoldService interface {
	PlaceHold(ctx context.Context, hold Hold) (Hold, error)
	ReleaseHold(ctx context.Context, holdID string) (Hold, error)
	CaptureHold(ctx context.Context, request CaptureHoldRequest) (CaptureResult, error)
	GetHold(ctx context.Context, holdID string) (Hold, error)
}

type Service interface {
	AssetService
	AccountService
	JournalService
	BalanceService
	HoldService
}
