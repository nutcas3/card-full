package issuing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/issuing"
	"full_card/internal/ledger"
)

type decisionFixture struct {
	fixture
	decisions  *issuing.DecisionService
	ledger     *ledger.SQLService
	card       issuing.Card
	fxPosition ledger.Account
	fxGain     ledger.Account
	fxLoss     ledger.Account
	fxRates    *mutableRateSource
}

func newDecisionFixture(t *testing.T, controls issuing.Controls, funding string) decisionFixture {
	t.Helper()
	f := newFixture(t)
	ctx := context.Background()

	ledgerService := ledger.NewSQLService(f.db.DB())

	bank, err := ledgerService.CreateAccount(ctx, ledger.Account{
		Class: ledger.AccountClassAsset, NormalBalance: ledger.NormalBalanceDebit, AssetCode: "KES",
	})
	if err != nil {
		t.Fatalf("create bank account: %v", err)
	}
	amount := decimal.RequireFromString(funding)
	entry := ledger.JournalEntry{
		IdempotencyKey: "funding-1", Type: "FUNDING", OccurredAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
	}
	postings := []ledger.Posting{
		{AccountID: bank.ID, AssetCode: "KES", Amount: amount, Direction: ledger.PostingDirectionDebit, Sequence: 1},
		{AccountID: f.account.ID, AssetCode: "KES", Amount: amount, Direction: ledger.PostingDirectionCredit, Sequence: 2},
	}
	if _, err := ledgerService.PostJournal(ctx, entry, postings); err != nil {
		t.Fatalf("post funding journal: %v", err)
	}

	input := validCardInput(f)
	input.Controls = controls
	card, err := f.programs.CreateCard(ctx, input)
	if err != nil {
		t.Fatalf("create card: %v", err)
	}
	card, err = f.programs.UpdateCardStatus(ctx, card.ID, issuing.CardStatusActive)
	if err != nil {
		t.Fatalf("activate card: %v", err)
	}
	return decisionFixture{
		fixture:   f,
		decisions: issuing.NewDecisionService(f.db.DB(), f.programs, ledgerService),
		ledger:    ledgerService,
		card:      card,
	}
}

func authRequest(f decisionFixture, key, amount string) issuing.AuthorizationRequest {
	return issuing.AuthorizationRequest{
		CardID:         f.card.ID,
		IdempotencyKey: key,
		Amount:         decimal.RequireFromString(amount),
		Currency:       "KES",
		MCC:            "5411",
		Country:        "KE",
		Channel:        issuing.ChannelEcommerce,
		STAN:           "000001",
		RRN:            "rrn-" + key,
		OccurredAt:     time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC),
	}
}

func approvedControls() issuing.Controls {
	return issuing.Controls{OnlineEnabled: true, ContactlessEnabled: true, ATMEnabled: true}
}

func TestDecisionApprovesAndPlacesHold(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "100")
	authorization, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "40"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if authorization.Status != issuing.AuthorizationStatusApproved || authorization.ResponseCode != "00" || authorization.HoldID == "" {
		t.Fatalf("unexpected authorization: %+v", authorization)
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected available balance 60, got %s", available)
	}
}

func TestDecisionReplayIsIdempotent(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "100")
	first, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "40"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	replay, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "40"))
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if replay.ID != first.ID || replay.HoldID != first.HoldID {
		t.Fatalf("expected idempotent replay, got %+v vs %+v", replay, first)
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected single hold only, available %s", available)
	}
}

func TestDecisionRejectsIdempotencyConflict(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "100")
	if _, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "40")); err != nil {
		t.Fatalf("authorize: %v", err)
	}
	changed := authRequest(f, "auth-1", "41")
	if _, err := f.decisions.Authorize(context.Background(), changed); !errors.Is(err, issuing.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
}

func TestDecisionDuplicateNetworkReferenceReturnsOriginal(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "100")
	if _, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "40")); err != nil {
		t.Fatalf("authorize: %v", err)
	}
	retransmission := authRequest(f, "auth-2", "40")
	retransmission.RRN = "rrn-auth-1"
	if _, err := f.decisions.Authorize(context.Background(), retransmission); err != nil {
		t.Fatalf("retransmission: %v", err)
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected duplicate transmission to not place a second hold, available %s", available)
	}
}

func TestDecisionDeclinesInactiveCard(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "100")
	card, err := f.programs.UpdateCardStatus(context.Background(), f.card.ID, issuing.CardStatusFrozen)
	if err != nil {
		t.Fatalf("freeze card: %v", err)
	}
	_ = card
	authorization, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "40"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if authorization.Status != issuing.AuthorizationStatusDeclined || authorization.ResponseCode != "05" || authorization.Reason != "card_not_active" {
		t.Fatalf("unexpected decline: %+v", authorization)
	}
}

func TestDecisionDeclinesControlViolations(t *testing.T) {
	controls := approvedControls()
	controls.ATMEnabled = false
	controls.BlockedMCCs = []string{"5999"}
	controls.AllowedCountries = []string{"KE"}
	f := newDecisionFixture(t, controls, "100")

	cases := []struct {
		name   string
		mutate func(*issuing.AuthorizationRequest)
		reason string
	}{
		{"blocked mcc", func(r *issuing.AuthorizationRequest) { r.MCC = "5999" }, "mcc_blocked"},
		{"country not allowed", func(r *issuing.AuthorizationRequest) { r.Country = "UG" }, "country_not_allowed"},
		{"channel disabled", func(r *issuing.AuthorizationRequest) { r.Channel = issuing.ChannelATM }, "channel_disabled"},
	}
	for index, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := authRequest(f, "auth-"+tc.name, "10")
			request.RRN = "rrn-case-" + string(rune('a'+index))
			tc.mutate(&request)
			authorization, err := f.decisions.Authorize(context.Background(), request)
			if err != nil {
				t.Fatalf("authorize: %v", err)
			}
			if authorization.Status != issuing.AuthorizationStatusDeclined || authorization.Reason != tc.reason {
				t.Fatalf("expected decline %s, got %+v", tc.reason, authorization)
			}
		})
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("expected no holds for declined decisions, available %s", available)
	}
}

func TestDecisionDeclinesInsufficientFunds(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "30")
	authorization, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "40"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if authorization.Status != issuing.AuthorizationStatusDeclined || authorization.ResponseCode != "51" || authorization.Reason != "insufficient_funds" {
		t.Fatalf("unexpected decline: %+v", authorization)
	}
}

func TestDecisionEnforcesVelocityCount(t *testing.T) {
	controls := approvedControls()
	controls.VelocityLimits = []issuing.VelocityLimit{{WindowSeconds: 3600, MaxCount: 1}}
	f := newDecisionFixture(t, controls, "100")

	first := authRequest(f, "auth-1", "10")
	if _, err := f.decisions.Authorize(context.Background(), first); err != nil {
		t.Fatalf("first authorize: %v", err)
	}
	second := authRequest(f, "auth-2", "10")
	second.STAN = "000002"
	authorization, err := f.decisions.Authorize(context.Background(), second)
	if err != nil {
		t.Fatalf("second authorize: %v", err)
	}
	if authorization.Status != issuing.AuthorizationStatusDeclined || authorization.ResponseCode != "65" || authorization.Reason != "velocity_count_exceeded" {
		t.Fatalf("expected velocity decline, got %+v", authorization)
	}
}

func TestDecisionEnforcesVelocityAmount(t *testing.T) {
	controls := approvedControls()
	controls.VelocityLimits = []issuing.VelocityLimit{{WindowSeconds: 3600, MaxAmount: decimal.NewFromInt(50)}}
	f := newDecisionFixture(t, controls, "100")

	first := authRequest(f, "auth-1", "40")
	if _, err := f.decisions.Authorize(context.Background(), first); err != nil {
		t.Fatalf("first authorize: %v", err)
	}
	second := authRequest(f, "auth-2", "20")
	second.STAN = "000002"
	authorization, err := f.decisions.Authorize(context.Background(), second)
	if err != nil {
		t.Fatalf("second authorize: %v", err)
	}
	if authorization.ResponseCode != "61" || authorization.Reason != "velocity_amount_exceeded" {
		t.Fatalf("expected velocity amount decline, got %+v", authorization)
	}
}
