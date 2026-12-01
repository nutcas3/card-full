package reconciliation

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type BreakType string

const (
	BreakTypeAmountMismatch      BreakType = "AMOUNT_MISMATCH"
	BreakTypeMissingLedgerEntry  BreakType = "MISSING_LEDGER_ENTRY"
	BreakTypeMissingClearing     BreakType = "MISSING_CLEARING_RECORD"
	BreakTypeDuplicateSettlement BreakType = "DUPLICATE_SETTLEMENT"
	BreakTypeFXVariance          BreakType = "FX_VARIANCE"
	BreakTypeLateReversal        BreakType = "LATE_REVERSAL"
	BreakTypeOrphanPayout        BreakType = "ORPHAN_PAYOUT"
	BreakTypeUnconfirmedChain    BreakType = "UNCONFIRMED_CHAIN_TRANSFER"
)

type Break struct {
	ID         string          `json:"id"`
	RunID      string          `json:"run_id"`
	Type       BreakType       `json:"type"`
	Reference  string          `json:"reference"`
	Amount     decimal.Decimal `json:"amount,omitempty"`
	Asset      string          `json:"asset,omitempty"`
	Resolved   bool            `json:"resolved"`
	CreatedAt  time.Time       `json:"created_at"`
	ResolvedAt time.Time       `json:"resolved_at,omitempty"`
}

type Run struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at,omitempty"`
}

type Service interface {
	Start(ctx context.Context, sourceRefs []string) (Run, error)
	ResolveBreak(ctx context.Context, breakID, resolution string) error
}

var ErrNotImplemented = errors.New("reconciliation service is not implemented yet")

type StarterService struct{}

func (StarterService) Start(context.Context, []string) (Run, error) { return Run{}, ErrNotImplemented }
func (StarterService) ResolveBreak(context.Context, string, string) error {
	return ErrNotImplemented
}
