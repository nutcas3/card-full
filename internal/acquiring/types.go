package acquiring

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type AuthorizationStatus string

const (
	AuthorizationStatusPending    AuthorizationStatus = "PENDING_AUTH"
	AuthorizationStatusAuthorized AuthorizationStatus = "AUTHORIZED"
	AuthorizationStatusCaptured   AuthorizationStatus = "CAPTURED"
	AuthorizationStatusReversed   AuthorizationStatus = "REVERSED"
	AuthorizationStatusExpired    AuthorizationStatus = "EXPIRED"
	AuthorizationStatusDeclined   AuthorizationStatus = "DECLINED"
)

type Authorization struct {
	ID             string              `json:"id"`
	MerchantID     string              `json:"merchant_id"`
	Amount         decimal.Decimal     `json:"amount"`
	Currency       string              `json:"currency"`
	Status         AuthorizationStatus `json:"status"`
	IdempotencyKey string              `json:"idempotency_key"`
	STAN           string              `json:"stan,omitempty"`
	RRN            string              `json:"rrn,omitempty"`
	NetworkCode    string              `json:"network_code,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
	UpdatedAt      time.Time           `json:"updated_at"`
}

type Service interface {
	Authorize(ctx context.Context, auth Authorization) (Authorization, error)
	Capture(ctx context.Context, authorizationID string, amount decimal.Decimal) error
	Reverse(ctx context.Context, authorizationID, reason string) error
	Refund(ctx context.Context, authorizationID string, amount decimal.Decimal, reason string) error
}

var ErrNotImplemented = errors.New("acquiring service is not implemented yet")

type StarterService struct{}

func (StarterService) Authorize(_ context.Context, auth Authorization) (Authorization, error) {
	return auth, ErrNotImplemented
}
func (StarterService) Capture(context.Context, string, decimal.Decimal) error {
	return ErrNotImplemented
}
func (StarterService) Reverse(context.Context, string, string) error { return ErrNotImplemented }
func (StarterService) Refund(context.Context, string, decimal.Decimal, string) error {
	return ErrNotImplemented
}
