package clearing

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type Record struct {
	ID                string          `json:"id"`
	BatchID           string          `json:"batch_id"`
	STAN              string          `json:"stan"`
	RRN               string          `json:"rrn"`
	AuthorizationID   string          `json:"authorization_id,omitempty"`
	MerchantID        string          `json:"merchant_id"`
	TerminalID        string          `json:"terminal_id"`
	Amount            decimal.Decimal `json:"amount"`
	Currency          string          `json:"currency"`
	InterchangeAmount decimal.Decimal `json:"interchange_amount,omitempty"`
	SchemeFeeAmount   decimal.Decimal `json:"scheme_fee_amount,omitempty"`
	PresentedAt       time.Time       `json:"presented_at"`
}

type Batch struct {
	ID          string    `json:"id"`
	Source      string    `json:"source"`
	RecordCount int       `json:"record_count"`
	ReceivedAt  time.Time `json:"received_at"`
}

type Matcher interface {
	Match(ctx context.Context, batch Batch, records []Record) error
}

var ErrNotImplemented = errors.New("clearing matcher is not implemented yet")

type StarterMatcher struct{}

func (StarterMatcher) Match(context.Context, Batch, []Record) error { return ErrNotImplemented }
