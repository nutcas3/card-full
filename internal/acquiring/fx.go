package acquiring

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

var ErrCrossCurrencyUnsupported = errors.New("cross-currency presentment requires a configured rate source and conversion positions")

// RateSource provides conversion rates at capture time. Rates express units
// of quote (settlement) asset per unit of base (transaction) asset. The
// acquiring model is pass-through: merchants bear rate movement between
// authorization and capture, so no fixed-rate guarantee or variance journals
// apply — the capture-time rate is recorded in journal metadata for audit.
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

// FXConfig wires cross-currency acquiring capture. Position accounts are
// per-asset house conversion positions: the transaction-currency leg absorbs
// the merchant credit in transaction currency, the settlement-currency leg
// funds the merchant credit in settlement currency, keeping every journal
// balanced per asset.
type FXConfig struct {
	Rates              RateSource
	PositionAccountIDs map[string]string // asset code -> house conversion position account
}

func (c *FXConfig) positionFor(asset string) string {
	if c == nil {
		return ""
	}
	return c.PositionAccountIDs[asset]
}

// conversionLegs converts the merchant credit (net payable plus reserve)
// from transaction currency into settlement currency at the capture-time
// rate. Same-currency captures return nil legs, signalling the unchanged
// single-currency waterfall. Rounding applies the settlement asset scale;
// the position debit equals the sum of the converted credits exactly so the
// settlement-currency postings balance by construction.
type fxConversion struct {
	rate               decimal.Decimal
	settlementAsset    string
	settlementScale    int32
	positionTxnAmount  decimal.Decimal // merchant credit expressed in txn currency
	netSettlement      decimal.Decimal
	reserveSettlement  decimal.Decimal
	positionSettlement decimal.Decimal
}

func (s *Service) planConversion(ctx context.Context, txnAsset string, settlementAsset string, settlementScale int32, netPayable, reserve decimal.Decimal, at time.Time) (*fxConversion, error) {
	if txnAsset == settlementAsset {
		return nil, nil
	}
	if s.fx == nil || s.fx.Rates == nil {
		return nil, ErrCrossCurrencyUnsupported
	}
	if s.fx.positionFor(txnAsset) == "" || s.fx.positionFor(settlementAsset) == "" {
		return nil, fmt.Errorf("%w: conversion position accounts for %s/%s", ErrCrossCurrencyUnsupported, txnAsset, settlementAsset)
	}
	rate, err := s.fx.Rates.Rate(ctx, txnAsset, settlementAsset, at)
	if err != nil {
		return nil, err
	}
	net := netPayable.Mul(rate).Round(settlementScale)
	reserveConverted := reserve.Mul(rate).Round(settlementScale)
	if !net.IsPositive() {
		return nil, fmt.Errorf("%w: converted net payable rounds to zero", ErrCrossCurrencyUnsupported)
	}
	return &fxConversion{
		rate:               rate,
		settlementAsset:    settlementAsset,
		settlementScale:    settlementScale,
		positionTxnAmount:  netPayable.Add(reserve),
		netSettlement:      net,
		reserveSettlement:  reserveConverted,
		positionSettlement: net.Add(reserveConverted),
	}, nil
}

// WithFX configures cross-currency presentment conversion on the service.
func (s *Service) WithFX(config FXConfig) {
	s.fx = &config
}

// captureMetadata records the waterfall and, for cross-currency captures, the
// conversion terms — the audit trail for the pass-through rate the merchant
// received.
func captureMetadata(request CaptureRequest, waterfall FeeWaterfall, conversion *fxConversion) map[string]any {
	metadata := map[string]any{
		"capture_key":      request.IdempotencyKey,
		"gross":            waterfall.Gross.String(),
		"mdr_fee":          waterfall.MDRFee.String(),
		"interchange_cost": waterfall.InterchangeCost.String(),
		"scheme_cost":      waterfall.SchemeCost.String(),
		"acquirer_markup":  waterfall.AcquirerMarkup.String(),
		"gateway_fee":      waterfall.GatewayFee.String(),
		"reserve_amount":   waterfall.ReserveAmount.String(),
	}
	if conversion != nil {
		metadata["fx_rate"] = conversion.rate.String()
		metadata["fx_settlement_asset"] = conversion.settlementAsset
		metadata["fx_net_settlement"] = conversion.netSettlement.String()
		metadata["fx_reserve_settlement"] = conversion.reserveSettlement.String()
	}
	return metadata
}
