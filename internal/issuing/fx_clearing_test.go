package issuing_test

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/issuing"
	"full_card/internal/ledger"
)

func decstr(value string) decimal.Decimal {
	return decimal.RequireFromString(value)
}

func ensureUSDAsset(t *testing.T, f decisionFixture) {
	t.Helper()
	if _, err := f.ledger.CreateAsset(context.Background(), ledger.Asset{Code: "USD", Type: ledger.AssetTypeFiat, Scale: 2}); err != nil {
		t.Fatalf("create usd asset: %v", err)
	}
}

func TestCrossCurrencyAuthorizationSizesHoldAtEstimateRate(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "10000.00")
	ensureUSDAsset(t, f)
	rates := issuing.StaticRateSource{Rates: map[string]decimal.Decimal{"USD:KES": decstr("130.00")}}
	f.decisions.WithFX(issuing.FXConfig{Rates: rates})

	request := authRequest(f, "fx-auth-1", "10.00")
	request.Currency = "USD"
	auth, err := f.decisions.Authorize(context.Background(), request)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if auth.AssetCode != "USD" || !auth.Amount.Equal(decstr("10.00")) {
		t.Fatalf("original amounts overwritten: %+v", auth)
	}
	if auth.FXEstimate == nil {
		t.Fatal("fx estimate missing")
	}
	// hold must be sized in funding currency at the estimate rate: 10 × 130
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available: %v", err)
	}
	if !available.Equal(decstr("8700.00")) {
		t.Fatalf("available = %s, want 8700 — hold of 1300 KES for 10 USD at 130", available)
	}
	if !auth.FXEstimate.Rate.Equal(decstr("130.00")) || !auth.FXEstimate.EstimatedQuoteCost.Equal(decstr("1300.00")) {
		t.Fatalf("estimate = %+v", auth.FXEstimate)
	}
}

func TestCrossCurrencyAuthorizationRejectedWithoutRateSource(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "10000.00")
	ensureUSDAsset(t, f)
	request := authRequest(f, "fx-auth-1", "10.00")
	request.Currency = "USD"
	if _, err := f.decisions.Authorize(context.Background(), request); err == nil {
		t.Fatal("cross-currency without rate source must fail, not silently convert 1:1")
	}
}

func crossCurrencyClearingFixture(t *testing.T, estimateRate, actualRate string) (decisionFixture, issuing.Authorization) {
	t.Helper()
	f := newDecisionFixture(t, approvedControls(), "10000.00")
	ensureUSDAsset(t, f)
	position, err := f.ledger.CreateAccount(context.Background(), ledger.Account{Class: ledger.AccountClassAsset, NormalBalance: ledger.NormalBalanceDebit, AssetCode: "KES"})
	if err != nil {
		t.Fatalf("position: %v", err)
	}
	gain, err := f.ledger.CreateAccount(context.Background(), ledger.Account{Class: ledger.AccountClassRevenue, NormalBalance: ledger.NormalBalanceCredit, AssetCode: "KES"})
	if err != nil {
		t.Fatalf("gain: %v", err)
	}
	loss, err := f.ledger.CreateAccount(context.Background(), ledger.Account{Class: ledger.AccountClassExpense, NormalBalance: ledger.NormalBalanceDebit, AssetCode: "KES"})
	if err != nil {
		t.Fatalf("loss: %v", err)
	}
	rates := &mutableRateSource{rate: decstr(estimateRate)}
	f.decisions.WithFX(issuing.FXConfig{Rates: rates, PositionAccountID: position.ID, GainAccountID: gain.ID, LossAccountID: loss.ID})
	f.fxPosition = position
	f.fxGain = gain
	f.fxLoss = loss
	f.fxRates = rates

	request := authRequest(f, "fx-auth-1", "10.00")
	request.Currency = "USD"
	auth, err := f.decisions.Authorize(context.Background(), request)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	rates.rate = decstr(actualRate)
	return f, auth
}

type mutableRateSource struct {
	rate decimal.Decimal
}

func (m *mutableRateSource) Rate(_ context.Context, _, _ string, _ time.Time) (decimal.Decimal, error) {
	return m.rate, nil
}

func clearingFor(f decisionFixture, auth issuing.Authorization, key, amount, currency string) issuing.ClearingRequest {
	return issuing.ClearingRequest{
		IdempotencyKey:      key,
		CardID:              f.card.ID,
		Amount:              decstr(amount),
		Currency:            currency,
		STAN:                auth.STAN,
		RRN:                 auth.RRN,
		SettlementAccountID: f.fxPosition.ID,
		OccurredAt:          time.Now().UTC(),
	}
}

func TestClearingRealizesLossWhenRateRises(t *testing.T) {
	f, auth := crossCurrencyClearingFixture(t, "130.00", "131.00")
	if _, err := f.decisions.Clear(context.Background(), clearingFor(f, auth, "fx-clear-1", "10.00", "USD")); err != nil {
		t.Fatalf("clear: %v", err)
	}
	// cardholder pays the guaranteed estimate amount: 1300 KES, not 1310
	balance, err := f.ledger.Balance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if !balance.Equal(decstr("8700.00")) {
		t.Fatalf("cardholder = %s, want 8700 — charged estimate 1300 not actual 1310", balance)
	}
	// house loss: 10 USD × (131 − 130) = 10 KES
	lossBalance, err := f.ledger.Balance(context.Background(), f.fxLoss.ID)
	if err != nil {
		t.Fatalf("loss balance: %v", err)
	}
	if !lossBalance.Equal(decstr("10.00")) {
		t.Fatalf("fx loss = %s, want 10", lossBalance)
	}
}

func TestClearingRealizesGainWhenRateFalls(t *testing.T) {
	f, auth := crossCurrencyClearingFixture(t, "130.00", "129.00")
	if _, err := f.decisions.Clear(context.Background(), clearingFor(f, auth, "fx-clear-1", "10.00", "USD")); err != nil {
		t.Fatalf("clear: %v", err)
	}
	gainBalance, err := f.ledger.Balance(context.Background(), f.fxGain.ID)
	if err != nil {
		t.Fatalf("gain balance: %v", err)
	}
	if !gainBalance.Equal(decstr("10.00")) {
		t.Fatalf("fx gain = %s, want 10", gainBalance)
	}
}

func TestSameRatePostsNoVariance(t *testing.T) {
	f, auth := crossCurrencyClearingFixture(t, "130.00", "130.00")
	if _, err := f.decisions.Clear(context.Background(), clearingFor(f, auth, "fx-clear-1", "10.00", "USD")); err != nil {
		t.Fatalf("clear: %v", err)
	}
	gainBalance, _ := f.ledger.Balance(context.Background(), f.fxGain.ID)
	lossBalance, _ := f.ledger.Balance(context.Background(), f.fxLoss.ID)
	if !gainBalance.IsZero() || !lossBalance.IsZero() {
		t.Fatalf("variance posted on zero movement: gain %s loss %s", gainBalance, lossBalance)
	}
}

func TestSameCurrencyClearingUnaffected(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "1000.00")
	auth, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "100.00"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if auth.FXEstimate != nil {
		t.Fatal("same-currency authorization must not carry an estimate")
	}
}
