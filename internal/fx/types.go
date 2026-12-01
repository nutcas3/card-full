package fx

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type Quote struct {
	ID         string          `json:"id"`
	BaseAsset  string          `json:"base_asset"`
	QuoteAsset string          `json:"quote_asset"`
	Rate       decimal.Decimal `json:"rate"`
	Spread     decimal.Decimal `json:"spread"`
	ExpiresAt  time.Time       `json:"expires_at"`
	CreatedAt  time.Time       `json:"created_at"`
	Provider   string          `json:"provider"`
}

type Service interface {
	LockQuote(ctx context.Context, baseAsset, quoteAsset string, amount decimal.Decimal) (Quote, error)
	Convert(ctx context.Context, quoteID string) error
}

var ErrNotImplemented = errors.New("fx service is not implemented yet")

type StarterService struct{}

func (StarterService) LockQuote(context.Context, string, string, decimal.Decimal) (Quote, error) {
	return Quote{}, ErrNotImplemented
}
func (StarterService) Convert(context.Context, string) error { return ErrNotImplemented }
