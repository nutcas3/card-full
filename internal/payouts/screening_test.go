package payouts_test

import (
	"context"
	"errors"
	"testing"

	"full_card/internal/payouts"
)

func TestListScreenerDeniesSanctionedDestinationBeforeFundsMove(t *testing.T) {
	screener := payouts.NewListScreener(map[string]string{"KE01001001": "sanctions designation SDN-1234"})
	f := newPayoutFixture(t)
	f.service = payouts.NewService(f.db.DB(), f.ledger, screener, map[string]payouts.Rail{"PESALINK": payouts.NewPesaLinkRail(f.simulator, "settlement-account-1")}, map[string]string{"PESALINK": f.clearing.ID})
	request := payoutRequest("screen-1", "500.00", "KE01001001")
	request.MerchantID = f.merchantID
	request.SourceAccountID = f.source.ID
	if _, err := f.service.Create(context.Background(), request); !errors.Is(err, payouts.ErrScreeningFailed) {
		t.Fatalf("err = %v, want screening failure", err)
	}
	// denied payouts never reserve funds: the source account stays fully available
	available, err := f.ledger.AvailableBalance(context.Background(), f.source.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(dec("1000.00")) {
		t.Fatalf("available = %s, want 1000.00 — no funds may be reserved for denied payouts", available)
	}
}

func TestListScreenerNormalizationAndRuntimeDeny(t *testing.T) {
	screener := payouts.NewListScreener(map[string]string{"abc 123": "test"})
	if err := screener.ScreenDestination(context.Background(), map[string]any{"account": "ABC123"}); err == nil {
		t.Fatal("normalized whitespace/case variant must be denied")
	}
	screener.Deny("XY Z", "runtime designation")
	if err := screener.ScreenDestination(context.Background(), map[string]any{"phone": "xyz"}); err == nil {
		t.Fatal("runtime-denied identifier must be denied")
	}
	if err := screener.ScreenDestination(context.Background(), map[string]any{"account": "clean-1"}); err != nil {
		t.Fatalf("clean destination: %v", err)
	}
}

func TestListScreenerPassesCleanDestinations(t *testing.T) {
	screener := payouts.NewListScreener(map[string]string{"bad-account": "x"})
	f := newPayoutFixture(t)
	f.service = payouts.NewService(f.db.DB(), f.ledger, screener, map[string]payouts.Rail{"PESALINK": payouts.NewPesaLinkRail(f.simulator, "settlement-account-1")}, map[string]string{"PESALINK": f.clearing.ID})
	payout := createFor(t, f, payoutRequest("screen-2", "500.00", "KE01001001"))
	if payout.ID == "" {
		t.Fatal("payout not persisted")
	}
}
