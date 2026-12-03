package issuing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

var ErrCrossCurrencyUnsupported = errors.New("cross-currency authorization requires a configured rate source")

// RateSource provides house conversion rates for cross-currency
// authorizations. Production implementations quote the treasury rate table
// or market feed; tests use StaticRateSource. Rates express units of quote
// (funding) asset per unit of base (transaction) asset.
type RateSource interface {
	Rate(ctx context.Context, baseAsset, quoteAsset string, at time.Time) (decimal.Decimal, error)
}

// StaticRateSource returns configured pair rates for tests and development.
type StaticRateSource struct {
	Rates map[string]decimal.Decimal
}

func (s StaticRateSource) Rate(_ context.Context, baseAsset, quoteAsset string, _ time.Time) (decimal.Decimal, error) {
	rate, ok := s.Rates[baseAsset+":"+quoteAsset]
	if !ok || !rate.IsPositive() {
		return decimal.Zero, fmt.Errorf("%w: no rate for %s/%s", ErrCrossCurrencyUnsupported, baseAsset, quoteAsset)
	}
	return rate, nil
}

// FXEstimate is the immutable authorization-time conversion record. The
// original transaction amount and currency are never overwritten; the
// estimate documents what the hold was sized on, and clearing compares the
// actual rate against it to realize variance.
type FXEstimate struct {
	BaseAsset          string          `json:"base_asset"`
	QuoteAsset         string          `json:"quote_asset"`
	Rate               decimal.Decimal `json:"rate"`
	EstimatedQuoteCost decimal.Decimal `json:"estimated_quote_cost"`
	EstimatedAt        time.Time       `json:"estimated_at"`
}

// FXConfig wires cross-currency issuing. Variance accounts realize the
// fixed-rate guarantee: cardholders are debited the estimated funding amount
// and the house absorbs rate movement between authorization and clearing.
type FXConfig struct {
	Rates             RateSource
	PositionAccountID string // house conversion position in funding currency
	GainAccountID     string
	LossAccountID     string
}

// convertAtEstimate sizes the hold in funding currency for a cross-currency
// authorization. Same-currency authorizations return the amount unchanged
// with no estimate.
func (c FXConfig) convertAtEstimate(ctx context.Context, amount decimal.Decimal, currency, fundingAsset string, scale int32, at time.Time) (decimal.Decimal, *FXEstimate, error) {
	if currency == fundingAsset {
		return amount, nil, nil
	}
	if c.Rates == nil {
		return decimal.Zero, nil, ErrCrossCurrencyUnsupported
	}
	rate, err := c.Rates.Rate(ctx, currency, fundingAsset, at)
	if err != nil {
		return decimal.Zero, nil, err
	}
	estimated := amount.Mul(rate).Round(scale)
	if !estimated.IsPositive() {
		return decimal.Zero, nil, fmt.Errorf("%w: conversion rounds to zero", ErrCrossCurrencyUnsupported)
	}
	return estimated, &FXEstimate{
		BaseAsset:          currency,
		QuoteAsset:         fundingAsset,
		Rate:               rate,
		EstimatedQuoteCost: estimated,
		EstimatedAt:        at.UTC(),
	}, nil
}
