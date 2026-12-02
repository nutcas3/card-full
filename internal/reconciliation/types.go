package reconciliation

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidRequest      = errors.New("reconciliation: invalid request")
	ErrNotFound            = errors.New("reconciliation: not found")
	ErrIdempotencyConflict = errors.New("reconciliation: idempotency key conflict")
	ErrBreakResolved       = errors.New("reconciliation: break already resolved")
)

// Break classifications produced by the matching pipeline.
const (
	BreakAmountMismatch      = "AMOUNT_MISMATCH"
	BreakMissingLedgerEntry  = "MISSING_LEDGER_ENTRY"
	BreakMissingClearing     = "MISSING_CLEARING_RECORD"
	BreakDuplicateSettlement = "DUPLICATE_SETTLEMENT"
	BreakFXVariance          = "FX_VARIANCE"
	BreakLateReversal        = "LATE_REVERSAL"
	BreakOrphanPayout        = "ORPHAN_PAYOUT"
	BreakUnconfirmedTransfer = "UNCONFIRMED_TRANSFER"
)

type RunStatus string

const (
	RunRunning   RunStatus = "RUNNING"
	RunCompleted RunStatus = "COMPLETED"
	RunFailed    RunStatus = "FAILED"
)

type Run struct {
	ID             string     `json:"id"`
	IdempotencyKey string     `json:"idempotency_key"`
	Scope          string     `json:"scope"`
	PeriodStart    time.Time  `json:"period_start"`
	PeriodEnd      time.Time  `json:"period_end"`
	Status         RunStatus  `json:"status"`
	InternalCount  int        `json:"internal_count"`
	ExternalCount  int        `json:"external_count"`
	InternalHash   string     `json:"internal_hash"`
	ExternalHash   string     `json:"external_hash"`
	Error          string     `json:"error,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
}

type Break struct {
	ID                     string          `json:"id"`
	RunID                  string          `json:"run_id"`
	Classification         string          `json:"classification"`
	InternalReference      string          `json:"internal_reference,omitempty"`
	ExternalReference      string          `json:"external_reference,omitempty"`
	Amount                 decimal.Decimal `json:"amount,omitempty"`
	AssetCode              string          `json:"asset_code,omitempty"`
	Detail                 string          `json:"detail,omitempty"`
	Status                 string          `json:"status"`
	Resolution             string          `json:"resolution,omitempty"`
	SuspenseJournalEntryID string          `json:"suspense_journal_entry_id,omitempty"`
	CreatedAt              time.Time       `json:"created_at"`
	ResolvedAt             *time.Time      `json:"resolved_at,omitempty"`
}

// Evidence is settlement evidence from outside the platform: bank statement
// lines, PesaLink status reports, or stablecoin chain transfer evidence.
type Evidence struct {
	ID             string          `json:"id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Source         string          `json:"source"`
	Reference      string          `json:"reference"`
	Amount         decimal.Decimal `json:"amount"`
	AssetCode      string          `json:"asset_code"`
	Counterparty   string          `json:"counterparty,omitempty"`
	OccurredAt     time.Time       `json:"occurred_at"`
}
