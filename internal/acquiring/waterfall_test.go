package acquiring_test

import (
	"testing"

	"github.com/shopspring/decimal"

	"full_card/internal/acquiring"
)

func dec(value string) decimal.Decimal {
	return decimal.RequireFromString(value)
}

func schedule(mdr, fixed, interchange, scheme, gateway string) acquiring.FeeSchedule {
	return acquiring.FeeSchedule{
		Version:         1,
		MDRRate:         dec(mdr),
		FixedFee:        dec(fixed),
		InterchangeRate: dec(interchange),
		SchemeRate:      dec(scheme),
		GatewayFixed:    dec(gateway),
	}
}

func TestCalculateWaterfallDecomposesMerchantPricing(t *testing.T) {
	waterfall, err := acquiring.CalculateWaterfall(dec("1000.00"), schedule("0.029", "10", "0.018", "0.002", "5"), decimal.Zero, 2)
	if err != nil {
		t.Fatalf("calculate waterfall: %v", err)
	}
	// mdr fee = 1000 * 0.029 + 10 = 39.00; interchange 18.00; scheme 2.00; markup 19.00
	if !waterfall.MDRFee.Equal(dec("39.00")) || !waterfall.InterchangeCost.Equal(dec("18.00")) || !waterfall.SchemeCost.Equal(dec("2.00")) || !waterfall.AcquirerMarkup.Equal(dec("19.00")) {
		t.Fatalf("unexpected waterfall fees: %+v", waterfall)
	}
	if !waterfall.GatewayFee.Equal(dec("5.00")) || !waterfall.NetPayable.Equal(dec("956.00")) || !waterfall.ReserveAmount.IsZero() {
		t.Fatalf("unexpected waterfall net: %+v", waterfall)
	}
}

func TestCalculateWaterfallAppliesReserveOnNet(t *testing.T) {
	waterfall, err := acquiring.CalculateWaterfall(dec("1000.00"), schedule("0.029", "10", "0.018", "0.002", "5"), dec("0.10"), 2)
	if err != nil {
		t.Fatalf("calculate waterfall: %v", err)
	}
	// net before reserve 956.00, reserve 10% = 95.60, net payable 860.40
	if !waterfall.ReserveAmount.Equal(dec("95.60")) || !waterfall.NetPayable.Equal(dec("860.40")) {
		t.Fatalf("unexpected reserve waterfall: %+v", waterfall)
	}
}

func TestCalculateWaterfallRoundsDeterministically(t *testing.T) {
	waterfall, err := acquiring.CalculateWaterfall(dec("33.33"), schedule("0.029", "0", "0.018", "0.002", "0"), decimal.Zero, 2)
	if err != nil {
		t.Fatalf("calculate waterfall: %v", err)
	}
	// mdr 33.33*0.029 = 0.96657 -> 0.97; interchange 0.59994 -> 0.60; scheme 0.06666 -> 0.07
	if !waterfall.MDRFee.Equal(dec("0.97")) || !waterfall.InterchangeCost.Equal(dec("0.60")) || !waterfall.SchemeCost.Equal(dec("0.07")) || !waterfall.AcquirerMarkup.Equal(dec("0.30")) {
		t.Fatalf("unexpected rounding: %+v", waterfall)
	}
}

func TestCalculateWaterfallRejectsNegativeMarkup(t *testing.T) {
	// fixed fee makes mdr large, so construct directly with rates that break validation-time invariant
	broken := acquiring.FeeSchedule{Version: 1, MDRRate: dec("0.001"), InterchangeRate: dec("0.018"), SchemeRate: dec("0.002")}
	if _, err := acquiring.CalculateWaterfall(dec("100.00"), broken, decimal.Zero, 2); err == nil {
		t.Fatal("expected negative markup to be rejected")
	}
}

func TestCalculateWaterfallRejectsNonPositiveGross(t *testing.T) {
	if _, err := acquiring.CalculateWaterfall(dec("0"), schedule("0.029", "0", "0.018", "0.002", "0"), decimal.Zero, 2); err == nil {
		t.Fatal("expected zero gross to be rejected")
	}
}
