// Package fx models foreign-exchange conversion for card settlement:
// versioned quote records with spread, explicit separation of
// authorization-time estimates from clearing-time actuals, and realized
// variance journal entries. Original estimated amounts are never overwritten;
// variance is posted as its own ledger movement.
package fx

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidQuote        = errors.New("fx: invalid quote")
	ErrInvalidConversion   = errors.New("fx: invalid conversion")
	ErrQuoteExpired        = errors.New("fx: quote expired")
	ErrNotFound            = errors.New("fx: not found")
	ErrIdempotencyConflict = errors.New("fx: idempotency key conflict")
)

type Quote struct {
	ID             string          `json:"id"`
	IdempotencyKey string          `json:"idempotency_key"`
	BaseAsset      string          `json:"base_asset"`
	QuoteAsset     string          `json:"quote_asset"`
	MidRate        decimal.Decimal `json:"mid_rate"`
	SpreadRate     decimal.Decimal `json:"spread_rate"`
	EffectiveRate  decimal.Decimal `json:"effective_rate"`
	Source         string          `json:"source"`
	QuotedAt       time.Time       `json:"quoted_at"`
	ExpiresAt      time.Time       `json:"expires_at"`
	RequestHash    string          `json:"request_hash"`
	CreatedAt      time.Time       `json:"created_at"`
}

type ConversionKind string

const (
	KindEstimate ConversionKind = "ESTIMATE"
	KindActual   ConversionKind = "ACTUAL"
)

// Conversion is one application of a quote. Estimates record what an
// authorization-time conversion would yield; actuals record what clearing
// really converted. Both are immutable records — variance between them is
// posted to the ledger rather than adjusting the original estimate.
type Conversion struct {
	ID                     string          `json:"id"`
	IdempotencyKey         string          `json:"idempotency_key"`
	QuoteID                string          `json:"quote_id"`
	Kind                   ConversionKind  `json:"kind"`
	ReferenceType          string          `json:"reference_type"`
	ReferenceID            string          `json:"reference_id"`
	BaseAmount             decimal.Decimal `json:"base_amount"`
	QuoteAmount            decimal.Decimal `json:"quote_amount"`
	JournalEntryID         string          `json:"journal_entry_id,omitempty"`
	VarianceJournalEntryID string          `json:"variance_journal_entry_id,omitempty"`
	CreatedAt              time.Time       `json:"created_at"`
}
