package payouts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidPayout       = errors.New("payouts: invalid payout")
	ErrInvalidTransition   = errors.New("payouts: invalid status transition")
	ErrNotFound            = errors.New("payouts: payout not found")
	ErrIdempotencyConflict = errors.New("payouts: idempotency key conflict")
)

type Status string

const (
	StatusCreated           Status = "CREATED"
	StatusComplianceChecked Status = "COMPLIANCE_CHECKED"
	StatusFundsReserved     Status = "FUNDS_RESERVED"
	StatusSubmitted         Status = "SUBMITTED"
	StatusAccepted          Status = "ACCEPTED"
	StatusPending           Status = "PENDING"
	StatusSettled           Status = "SETTLED"
	StatusFailed            Status = "FAILED"
	StatusRefundQueued      Status = "REFUND_QUEUED"
	StatusClosed            Status = "CLOSED"
)

// validTransitions encodes the payout orchestration state machine. SETTLED and
// CLOSED are terminal for successful payouts; FAILED payouts release reserved
// funds and close unless the source funds were crypto, in which case the
// refund queue handles stablecoin conversion back.
var validTransitions = map[Status][]Status{
	StatusCreated:           {StatusComplianceChecked, StatusFailed},
	StatusComplianceChecked: {StatusFundsReserved, StatusFailed},
	StatusFundsReserved:     {StatusSubmitted, StatusFailed},
	StatusSubmitted:         {StatusAccepted, StatusPending, StatusSettled, StatusFailed},
	StatusAccepted:          {StatusPending, StatusSettled, StatusFailed},
	StatusPending:           {StatusSettled, StatusFailed},
	StatusSettled:           {StatusClosed},
	StatusFailed:            {StatusRefundQueued, StatusClosed},
	StatusRefundQueued:      {StatusClosed},
}

func ValidateTransition(from, to Status) error {
	for _, candidate := range validTransitions[from] {
		if candidate == to {
			return nil
		}
	}
	return fmt.Errorf("%w: cannot move payout from %s to %s", ErrInvalidTransition, from, to)
}

type Payout struct {
	ID                string          `json:"id"`
	IdempotencyKey    string          `json:"idempotency_key"`
	MerchantID        string          `json:"merchant_id"`
	Rail              string          `json:"rail"`
	Amount            decimal.Decimal `json:"amount"`
	AssetCode         string          `json:"asset_code"`
	Destination       map[string]any  `json:"destination"`
	Status            Status          `json:"status"`
	HoldID            string          `json:"hold_id,omitempty"`
	ProviderReference string          `json:"provider_reference,omitempty"`
	FailureReason     string          `json:"failure_reason,omitempty"`
	SettlementBatchID string          `json:"settlement_batch_id,omitempty"`
	RequestHash       string          `json:"request_hash"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

// RailSubmission is the rail adapter's response to payout initiation.
type RailSubmission struct {
	ProviderReference string `json:"provider_reference"`
	Accepted          bool   `json:"accepted"`
	FailureReason     string `json:"failure_reason,omitempty"`
}

// RailStatus reports the provider-side state of a submitted payout.
type RailStatus struct {
	Settled       bool   `json:"settled"`
	Failed        bool   `json:"failed"`
	FailureReason string `json:"failure_reason,omitempty"`
}

// Rail is the payout rail port. Implementations map orchestration requests to
// rail-specific initiation models — PesaLink uses ISO 20022 pacs.008/pacs.002
// semantics — while the orchestration state machine stays rail-agnostic.
type Rail interface {
	Name() string
	Submit(ctx context.Context, payout Payout) (RailSubmission, error)
	Status(ctx context.Context, providerReference string) (RailStatus, error)
}

// Screener is the compliance port consulted before funds are reserved. The
// fixture implementation passes everything; production adapters wire sanction
// and exposure screening.
type Screener interface {
	ScreenDestination(ctx context.Context, destination map[string]any) error
}

type passThroughScreener struct{}

func (passThroughScreener) ScreenDestination(context.Context, map[string]any) error { return nil }

func PassThroughScreener() Screener { return passThroughScreener{} }
