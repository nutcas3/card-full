package ledger_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/ledger"
)

type captureFixture struct {
	service    *ledger.SQLService
	cash       ledger.Account
	settlement ledger.Account
	hold       ledger.Hold
}

func newCaptureFixture(t *testing.T, holdAmount string) captureFixture {
	t.Helper()
	service := newTestSQLService(t)
	createTestAsset(t, service)
	ctx := context.Background()
	bank, err := service.CreateAccount(ctx, ledger.Account{
		Class: ledger.AccountClassAsset, NormalBalance: ledger.NormalBalanceDebit, AssetCode: "KES",
	})
	if err != nil {
		t.Fatalf("create bank account: %v", err)
	}
	cash, err := service.CreateAccount(ctx, ledger.Account{
		Class: ledger.AccountClassLiability, NormalBalance: ledger.NormalBalanceCredit, AssetCode: "KES",
	})
	if err != nil {
		t.Fatalf("create cardholder account: %v", err)
	}

	entry := ledger.JournalEntry{IdempotencyKey: "capture-funding-1", Type: "FUNDING", OccurredAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)}
	postings := []ledger.Posting{
		{AccountID: bank.ID, AssetCode: "KES", Amount: decimal.NewFromInt(100), Direction: ledger.PostingDirectionDebit, Sequence: 1},
		{AccountID: cash.ID, AssetCode: "KES", Amount: decimal.NewFromInt(100), Direction: ledger.PostingDirectionCredit, Sequence: 2},
	}
	if _, err := service.PostJournal(context.Background(), entry, postings); err != nil {
		t.Fatalf("post funding journal: %v", err)
	}

	settlement, err := service.CreateAccount(context.Background(), ledger.Account{
		Class: ledger.AccountClassLiability, NormalBalance: ledger.NormalBalanceCredit, AssetCode: "KES",
	})
	if err != nil {
		t.Fatalf("create settlement account: %v", err)
	}

	hold, err := service.PlaceHold(context.Background(), ledger.Hold{
		AccountID: cash.ID, AssetCode: "KES", Amount: decimal.RequireFromString(holdAmount), IdempotencyKey: "capture-hold-1",
	})
	if err != nil {
		t.Fatalf("place hold: %v", err)
	}
	return captureFixture{service: service, cash: cash, settlement: settlement, hold: hold}
}

func captureRequest(f captureFixture, key, amount string, releaseRemainder bool) ledger.CaptureHoldRequest {
	return ledger.CaptureHoldRequest{
		HoldID:                f.hold.ID,
		Amount:                decimal.RequireFromString(amount),
		CounterpartyAccountID: f.settlement.ID,
		ReleaseRemainder:      releaseRemainder,
		Entry: ledger.JournalEntry{
			IdempotencyKey: key,
			Type:           "CAPTURE",
			ReferenceType:  "clearing",
			ReferenceID:    "clearing-1",
			OccurredAt:     time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC),
		},
	}
}

func balances(t *testing.T, service *ledger.SQLService, accountID string) (posted, available decimal.Decimal) {
	t.Helper()
	posted, err := service.Balance(context.Background(), accountID)
	if err != nil {
		t.Fatalf("posted balance: %v", err)
	}
	available, err = service.AvailableBalance(context.Background(), accountID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	return posted, available
}

func TestCaptureHoldFullyConsumesHold(t *testing.T) {
	f := newCaptureFixture(t, "40")
	result, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "40", false))
	if err != nil {
		t.Fatalf("capture hold: %v", err)
	}
	if result.Hold.Status != ledger.HoldStatusCaptured || !result.Hold.CapturedAmount.Equal(decimal.NewFromInt(40)) || result.Hold.CapturedJournalEntryID != result.Journal.ID {
		t.Fatalf("unexpected captured hold: %+v", result.Hold)
	}
	posted, available := balances(t, f.service, f.cash.ID)
	if !posted.Equal(decimal.NewFromInt(60)) || !available.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected posted/available 60/60, got %s/%s", posted, available)
	}
	settlementBalance, err := f.service.Balance(context.Background(), f.settlement.ID)
	if err != nil {
		t.Fatalf("settlement balance: %v", err)
	}
	if !settlementBalance.Equal(decimal.NewFromInt(40)) {
		t.Fatalf("expected settlement balance 40, got %s", settlementBalance)
	}
}

func TestCaptureHoldPartialKeepsRemainderHeld(t *testing.T) {
	f := newCaptureFixture(t, "40")
	result, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "15", false))
	if err != nil {
		t.Fatalf("capture hold: %v", err)
	}
	if result.Hold.Status != ledger.HoldStatusActive || !result.Hold.CapturedAmount.Equal(decimal.NewFromInt(15)) {
		t.Fatalf("unexpected partially captured hold: %+v", result.Hold)
	}
	posted, available := balances(t, f.service, f.cash.ID)
	if !posted.Equal(decimal.NewFromInt(85)) || !available.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected posted/available 85/60, got %s/%s", posted, available)
	}
}

func TestCaptureHoldPartialWithRemainderRelease(t *testing.T) {
	f := newCaptureFixture(t, "40")
	result, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "15", true))
	if err != nil {
		t.Fatalf("capture hold: %v", err)
	}
	if result.Hold.Status != ledger.HoldStatusCaptured || !result.Hold.CapturedAmount.Equal(decimal.NewFromInt(15)) {
		t.Fatalf("unexpected captured hold: %+v", result.Hold)
	}
	_, available := balances(t, f.service, f.cash.ID)
	if !available.Equal(decimal.NewFromInt(85)) {
		t.Fatalf("expected remainder released, available 85, got %s", available)
	}
}

func TestCaptureHoldSupportsMultiplePartialCaptures(t *testing.T) {
	f := newCaptureFixture(t, "40")
	first, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "10", false))
	if err != nil {
		t.Fatalf("first capture: %v", err)
	}
	if first.Hold.Status != ledger.HoldStatusActive {
		t.Fatalf("expected hold to stay active, got %+v", first.Hold)
	}
	second, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-2", "10", false))
	if err != nil {
		t.Fatalf("second capture: %v", err)
	}
	if !second.Hold.CapturedAmount.Equal(decimal.NewFromInt(20)) || second.Hold.Status != ledger.HoldStatusActive {
		t.Fatalf("unexpected hold after second capture: %+v", second.Hold)
	}
	posted, available := balances(t, f.service, f.cash.ID)
	if !posted.Equal(decimal.NewFromInt(80)) || !available.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected posted/available 80/60, got %s/%s", posted, available)
	}
}

func TestCaptureHoldRejectsAmountAboveRemaining(t *testing.T) {
	f := newCaptureFixture(t, "40")
	if _, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "41", false)); !errors.Is(err, ledger.ErrInvalidHold) {
		t.Fatalf("expected ErrInvalidHold, got %v", err)
	}
	if _, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-2", "10", false)); err != nil {
		t.Fatalf("partial capture: %v", err)
	}
	if _, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-3", "31", false)); !errors.Is(err, ledger.ErrInvalidHold) {
		t.Fatalf("expected ErrInvalidHold above remaining, got %v", err)
	}
}

func TestCaptureHoldReplayIsIdempotent(t *testing.T) {
	f := newCaptureFixture(t, "40")
	first, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "15", false))
	if err != nil {
		t.Fatalf("capture hold: %v", err)
	}
	replay, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "15", false))
	if err != nil {
		t.Fatalf("replay capture: %v", err)
	}
	if replay.Journal.ID != first.Journal.ID || !replay.Hold.CapturedAmount.Equal(decimal.NewFromInt(15)) {
		t.Fatalf("expected idempotent replay, got %+v", replay)
	}
	posted, _ := balances(t, f.service, f.cash.ID)
	if !posted.Equal(decimal.NewFromInt(85)) {
		t.Fatalf("expected single capture movement, posted %s", posted)
	}
}

func TestCaptureHoldRejectsConflictingKey(t *testing.T) {
	f := newCaptureFixture(t, "40")
	if _, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "15", false)); err != nil {
		t.Fatalf("capture hold: %v", err)
	}
	if _, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "16", false)); !errors.Is(err, ledger.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
}

func TestCaptureHoldRejectsReleasedHold(t *testing.T) {
	f := newCaptureFixture(t, "40")
	if _, err := f.service.ReleaseHold(context.Background(), f.hold.ID); err != nil {
		t.Fatalf("release hold: %v", err)
	}
	if _, err := f.service.CaptureHold(context.Background(), captureRequest(f, "capture-1", "15", false)); !errors.Is(err, ledger.ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState, got %v", err)
	}
}
