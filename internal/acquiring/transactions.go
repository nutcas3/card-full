package acquiring

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

type TransactionStatus string

const (
	TransactionStatusAuthorized        TransactionStatus = "AUTHORIZED"
	TransactionStatusDeclined          TransactionStatus = "DECLINED"
	TransactionStatusPartiallyCaptured TransactionStatus = "PARTIALLY_CAPTURED"
	TransactionStatusCaptured          TransactionStatus = "CAPTURED"
	TransactionStatusReversed          TransactionStatus = "REVERSED"
	TransactionStatusPartiallyRefunded TransactionStatus = "PARTIALLY_REFUNDED"
	TransactionStatusRefunded          TransactionStatus = "REFUNDED"
)

type Transaction struct {
	ID             string            `json:"id"`
	IdempotencyKey string            `json:"idempotency_key"`
	MerchantID     string            `json:"merchant_id"`
	Amount         decimal.Decimal   `json:"amount"`
	AssetCode      string            `json:"asset_code"`
	Status         TransactionStatus `json:"status"`
	CapturedAmount decimal.Decimal   `json:"captured_amount"`
	RefundedAmount decimal.Decimal   `json:"refunded_amount"`
	ApprovalCode   string            `json:"approval_code,omitempty"`
	ResponseCode   string            `json:"response_code"`
	STAN           string            `json:"stan,omitempty"`
	RRN            string            `json:"rrn,omitempty"`
	CardTokenRef   string            `json:"card_token_ref"`
	FeeScheduleID  string            `json:"fee_schedule_id,omitempty"`
	RequestHash    string            `json:"request_hash"`
	OccurredAt     time.Time         `json:"occurred_at"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

type AuthorizeRequest struct {
	IdempotencyKey string          `json:"idempotency_key"`
	MerchantID     string          `json:"merchant_id"`
	Amount         decimal.Decimal `json:"amount"`
	Currency       string          `json:"currency"`
	CardTokenRef   string          `json:"card_token_ref"`
	OccurredAt     time.Time       `json:"occurred_at"`
}

type AuthorizationOutcome struct {
	Approved     bool   `json:"approved"`
	ResponseCode string `json:"response_code"`
	ApprovalCode string `json:"approval_code,omitempty"`
	STAN         string `json:"stan,omitempty"`
	RRN          string `json:"rrn,omitempty"`
}

// Authorizer is the port to the network switch. Implementations route the
// authorization upstream; tests use scripted fakes and production wiring is
// provided by the ISO 8583 switch adapter.
type Authorizer interface {
	Authorize(ctx context.Context, request AuthorizeRequest) (AuthorizationOutcome, error)
}

type CaptureRequest struct {
	IdempotencyKey string          `json:"idempotency_key"`
	TransactionID  string          `json:"transaction_id"`
	Amount         decimal.Decimal `json:"amount"`
	OccurredAt     time.Time       `json:"occurred_at"`
}

type RefundRequest struct {
	IdempotencyKey string          `json:"idempotency_key"`
	TransactionID  string          `json:"transaction_id"`
	Amount         decimal.Decimal `json:"amount"`
	Reason         string          `json:"reason,omitempty"`
	OccurredAt     time.Time       `json:"occurred_at"`
}
