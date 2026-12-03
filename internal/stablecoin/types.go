// Package stablecoin implements provider-first stablecoin treasury
// settlement: conversion quotes, treasury transfers with confirmation
// tracking, KYT screening before accepting or disbursing, and asynchronous
// finality reconciliation. Ledger holds provide atomicity first; provider
// confirmation finality is reconciled second.
package stablecoin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidTransfer     = errors.New("stablecoin: invalid transfer")
	ErrInvalidTransition   = errors.New("stablecoin: invalid status transition")
	ErrScreeningFailed     = errors.New("stablecoin: address screening failed")
	ErrNotFound            = errors.New("stablecoin: not found")
	ErrIdempotencyConflict = errors.New("stablecoin: idempotency key conflict")
)

type Status string

const (
	StatusQuoted          Status = "QUOTED"
	StatusPendingProvider Status = "PENDING_PROVIDER"
	StatusSubmitted       Status = "SUBMITTED"
	StatusConfirming      Status = "CONFIRMING"
	StatusConfirmed       Status = "CONFIRMED"
	StatusFailed          Status = "FAILED"
	StatusReturned        Status = "RETURNED"
	StatusCancelled       Status = "CANCELLED"
)

var validTransitions = map[Status][]Status{
	StatusQuoted:          {StatusPendingProvider, StatusCancelled},
	StatusPendingProvider: {StatusSubmitted, StatusFailed, StatusCancelled},
	StatusSubmitted:       {StatusConfirming, StatusFailed},
	StatusConfirming:      {StatusConfirmed, StatusFailed},
	StatusConfirmed:       {StatusReturned},
	StatusFailed:          {StatusReturned},
}

func ValidateTransition(from, to Status) error {
	for _, candidate := range validTransitions[from] {
		if candidate == to {
			return nil
		}
	}
	return fmt.Errorf("%w: cannot move transfer from %s to %s", ErrInvalidTransition, from, to)
}

type Direction string

const (
	DirectionInbound  Direction = "INBOUND"
	DirectionOutbound Direction = "OUTBOUND"
)

type Transfer struct {
	ID                    string          `json:"id"`
	IdempotencyKey        string          `json:"idempotency_key"`
	Direction             Direction       `json:"direction"`
	AssetCode             string          `json:"asset_code"`
	Chain                 string          `json:"chain"`
	Network               string          `json:"network"`
	Amount                decimal.Decimal `json:"amount"`
	SourceAddress         string          `json:"source_address"`
	DestinationAddress    string          `json:"destination_address"`
	Status                Status          `json:"status"`
	HoldID                string          `json:"hold_id,omitempty"`
	LedgerAccountID       string          `json:"ledger_account_id,omitempty"`
	ProviderReference     string          `json:"provider_reference,omitempty"`
	ChainTransactionHash  string          `json:"chain_transaction_hash,omitempty"`
	Confirmations         int             `json:"confirmations"`
	RequiredConfirmations int             `json:"required_confirmations"`
	FailureReason         string          `json:"failure_reason,omitempty"`
	RequestHash           string          `json:"request_hash"`
	CreatedAt             time.Time       `json:"created_at"`
	UpdatedAt             time.Time       `json:"updated_at"`
}

// Provider port types, following the plan interface.

type WalletAddress struct {
	Address string `json:"address"`
	Chain   string `json:"chain"`
	Network string `json:"network"`
}

type ConversionQuoteRequest struct {
	BaseAsset  string          `json:"base_asset"`
	QuoteAsset string          `json:"quote_asset"`
	Amount     decimal.Decimal `json:"amount"`
	Chain      string          `json:"chain"`
	Network    string          `json:"network"`
}

type ConversionQuote struct {
	ProviderReference string          `json:"provider_reference"`
	Rate              decimal.Decimal `json:"rate"`
	Fee               decimal.Decimal `json:"fee"`
	ExpiresAt         time.Time       `json:"expires_at"`
}

type TreasuryTransferRequest struct {
	IdempotencyKey     string          `json:"idempotency_key"`
	Asset              string          `json:"asset"`
	Chain              string          `json:"chain"`
	Network            string          `json:"network"`
	Amount             decimal.Decimal `json:"amount"`
	SourceAddress      string          `json:"source_address"`
	DestinationAddress string          `json:"destination_address"`
}

type ProviderTransfer struct {
	ProviderReference string `json:"provider_reference"`
	Accepted          bool   `json:"accepted"`
	FailureReason     string `json:"failure_reason,omitempty"`
}

type ProviderTransferStatus struct {
	ProviderReference    string `json:"provider_reference"`
	ChainTransactionHash string `json:"chain_transaction_hash,omitempty"`
	Confirmations        int    `json:"confirmations"`
	Confirmed            bool   `json:"confirmed"`
	Failed               bool   `json:"failed"`
	Returned             bool   `json:"returned"`
	FailureReason        string `json:"failure_reason,omitempty"`
}

type ScreeningResult struct {
	Passed     bool      `json:"passed"`
	RiskLevel  string    `json:"risk_level"`
	Detail     string    `json:"detail,omitempty"`
	ScreenedAt time.Time `json:"screened_at"`
}

// StablecoinProvider is the provider port. Production adapters are gated on
// the chosen provider and credentials; the simulator implements the same
// interface for tests and local development.
type StablecoinProvider interface {
	Quote(ctx context.Context, req ConversionQuoteRequest) (ConversionQuote, error)
	Transfer(ctx context.Context, req TreasuryTransferRequest) (ProviderTransfer, error)
	Status(ctx context.Context, providerReference string) (ProviderTransferStatus, error)
	Screen(ctx context.Context, address WalletAddress) (ScreeningResult, error)
}
