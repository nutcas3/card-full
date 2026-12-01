package stablecoin

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type TransferStatus string

const (
	TransferStatusQuoted          TransferStatus = "QUOTED"
	TransferStatusPendingProvider TransferStatus = "PENDING_PROVIDER"
	TransferStatusSubmitted       TransferStatus = "SUBMITTED"
	TransferStatusConfirming      TransferStatus = "CONFIRMING"
	TransferStatusConfirmed       TransferStatus = "CONFIRMED"
	TransferStatusFailed          TransferStatus = "FAILED"
	TransferStatusReturned        TransferStatus = "RETURNED"
	TransferStatusCancelled       TransferStatus = "CANCELLED"
)

type TreasuryTransfer struct {
	ID             string          `json:"id"`
	Provider       string          `json:"provider"`
	ProviderRef    string          `json:"provider_ref,omitempty"`
	Asset          string          `json:"asset"`
	Chain          string          `json:"chain"`
	Amount         decimal.Decimal `json:"amount"`
	DestinationRef string          `json:"destination_ref"`
	Status         TransferStatus  `json:"status"`
	TxHash         string          `json:"tx_hash,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

type ScreeningResult struct {
	Allowed bool   `json:"allowed"`
	Risk    string `json:"risk,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

type Provider interface {
	Quote(ctx context.Context, asset, targetCurrency string, amount decimal.Decimal) (decimal.Decimal, error)
	Transfer(ctx context.Context, transfer TreasuryTransfer) (TreasuryTransfer, error)
	Status(ctx context.Context, providerReference string) (TransferStatus, error)
	Screen(ctx context.Context, address string) (ScreeningResult, error)
}

var ErrNotImplemented = errors.New("stablecoin provider is not implemented yet")

type StarterProvider struct{}

func (StarterProvider) Quote(context.Context, string, string, decimal.Decimal) (decimal.Decimal, error) {
	return decimal.Zero, ErrNotImplemented
}
func (StarterProvider) Transfer(_ context.Context, transfer TreasuryTransfer) (TreasuryTransfer, error) {
	return transfer, ErrNotImplemented
}
func (StarterProvider) Status(context.Context, string) (TransferStatus, error) {
	return TransferStatusPendingProvider, ErrNotImplemented
}
func (StarterProvider) Screen(context.Context, string) (ScreeningResult, error) {
	return ScreeningResult{}, ErrNotImplemented
}
