package payouts

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type Status string

const (
	StatusCreated           Status = "CREATED"
	StatusComplianceChecked Status = "COMPLIANCE_CHECKED"
	StatusQuoteLocked       Status = "QUOTE_LOCKED"
	StatusFundsReserved     Status = "FUNDS_RESERVED"
	StatusSubmitted         Status = "SUBMITTED"
	StatusAccepted          Status = "ACCEPTED"
	StatusPending           Status = "PENDING"
	StatusSettled           Status = "SETTLED"
	StatusFailed            Status = "FAILED"
	StatusRefundQueued      Status = "REFUND_QUEUED"
	StatusClosed            Status = "CLOSED"
)

type Instruction struct {
	ID             string          `json:"id"`
	Rail           string          `json:"rail"`
	BeneficiaryRef string          `json:"beneficiary_ref"`
	Amount         decimal.Decimal `json:"amount"`
	Currency       string          `json:"currency"`
	Status         Status          `json:"status"`
	IdempotencyKey string          `json:"idempotency_key"`
	ProviderRef    string          `json:"provider_ref,omitempty"`
	FailureReason  string          `json:"failure_reason,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

type RailAdapter interface {
	Lookup(ctx context.Context, beneficiaryRef string) (map[string]string, error)
	Submit(ctx context.Context, instruction Instruction) (Instruction, error)
	Status(ctx context.Context, providerRef string) (Status, error)
}

var ErrNotImplemented = errors.New("payout rail adapter is not implemented yet")

type StarterRailAdapter struct{}

func (StarterRailAdapter) Lookup(context.Context, string) (map[string]string, error) {
	return nil, ErrNotImplemented
}
func (StarterRailAdapter) Submit(_ context.Context, instruction Instruction) (Instruction, error) {
	return instruction, ErrNotImplemented
}
func (StarterRailAdapter) Status(context.Context, string) (Status, error) {
	return StatusPending, ErrNotImplemented
}
