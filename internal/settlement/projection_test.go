package settlement_test

import (
	"context"
	"testing"

	"full_card/internal/settlement"
)

func TestPlatformPositionAggregatesPayablesReservesAndObligations(t *testing.T) {
	f := newSettlementFixture(t)
	ctx := context.Background()
	captureVolume(t, f, "proj-1", "1000.00")

	positions, err := f.service.PlatformPosition(ctx)
	if err != nil {
		t.Fatalf("platform position: %v", err)
	}
	if len(positions) == 0 {
		t.Fatal("no positions projected")
	}
	var kes *settlement.AssetPosition
	for index := range positions {
		if positions[index].AssetCode == "KES" {
			kes = &positions[index]
		}
	}
	if kes == nil {
		t.Fatalf("no KES position in %+v", positions)
	}
	if !kes.MerchantPayable.IsPositive() {
		t.Fatalf("merchant payable = %s, want positive after captures", kes.MerchantPayable)
	}
	if !kes.NetObligation.GreaterThanOrEqual(kes.MerchantPayable) {
		t.Fatalf("net obligation %s must cover payable %s", kes.NetObligation, kes.MerchantPayable)
	}
}
