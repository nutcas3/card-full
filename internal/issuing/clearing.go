package issuing

import (
	"time"

	"github.com/shopspring/decimal"
)

type ClearingStatus string

const (
	ClearingStatusCleared          ClearingStatus = "CLEARED"
	ClearingStatusPartiallyCleared ClearingStatus = "PARTIALLY_CLEARED"
	ClearingStatusForcePosted      ClearingStatus = "FORCE_POSTED"
)

type ClearingRequest struct {
	IdempotencyKey      string          `json:"idempotency_key"`
	CardID              string          `json:"card_id"`
	Amount              decimal.Decimal `json:"amount"`
	Currency            string          `json:"currency"`
	STAN                string          `json:"stan"`
	RRN                 string          `json:"rrn"`
	SettlementAccountID string          `json:"settlement_account_id"`
	OccurredAt          time.Time       `json:"occurred_at"`
}

type ClearingRecord struct {
	ID                    string          `json:"id"`
	IdempotencyKey        string          `json:"idempotency_key"`
	CardID                string          `json:"card_id"`
	AuthorizationID       string          `json:"authorization_id,omitempty"`
	Amount                decimal.Decimal `json:"amount"`
	AssetCode             string          `json:"asset_code"`
	STAN                  string          `json:"stan"`
	RRN                   string          `json:"rrn"`
	Status                ClearingStatus  `json:"status"`
	CaptureJournalEntryID string          `json:"capture_journal_entry_id,omitempty"`
	MismatchAmount        decimal.Decimal `json:"mismatch_amount"`
	ForcePost             bool            `json:"force_post"`
	RequestHash           string          `json:"request_hash"`
	OccurredAt            time.Time       `json:"occurred_at"`
	CreatedAt             time.Time       `json:"created_at"`
}
