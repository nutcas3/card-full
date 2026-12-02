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

type clearingFixture struct {
	decisionFixture
	settlement ledger.Account
}

func newClearingFixture(t *testing.T, funding string) clearingFixture {
	t.Helper()
	f := newDecisionFixture(t, approvedControls(), funding)
	settlement, err := f.ledger.CreateAccount(context.Background(), ledger.Account{
		Class: ledger.AccountClassLiability, NormalBalance: ledger.NormalBalanceCredit, AssetCode: "KES",
	})
	if err != nil {
		t.Fatalf("create settlement account: %v", err)
	}
	return clearingFixture{decisionFixture: f, settlement: settlement}
}

func authorizeAndApprove(t *testing.T, f clearingFixture, key, amount string) issuing.Authorization {
	t.Helper()
	request := authRequest(f.decisionFixture, key, amount)
	authorization, err := f.decisions.Authorize(context.Background(), request)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if authorization.Status != issuing.AuthorizationStatusApproved {
		t.Fatalf("expected approval, got %+v", authorization)
	}
	return authorization
}

func clearingRequest(f clearingFixture, key, amount, stan, rrn string) issuing.ClearingRequest {
	return issuing.ClearingRequest{
		IdempotencyKey:      key,
		CardID:              f.card.ID,
		Amount:              decimal.RequireFromString(amount),
		Currency:            "KES",
		STAN:                stan,
		RRN:                 rrn,
		SettlementAccountID: f.settlement.ID,
		OccurredAt:          time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC),
	}
}

func TestClearingMatchesAndCapturesAuthorization(t *testing.T) {
	f := newClearingFixture(t, "100")
	authorization := authorizeAndApprove(t, f, "auth-1", "40")

	record, err := f.decisions.Clear(context.Background(), clearingRequest(f, "clear-1", "40", "000001", "rrn-auth-1"))
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if record.Status != issuing.ClearingStatusCleared || record.AuthorizationID != authorization.ID || !record.MismatchAmount.IsZero() || record.ForcePost {
		t.Fatalf("unexpected clearing record: %+v", record)
	}
	posted, err := f.ledger.Balance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("posted balance: %v", err)
	}
	if !posted.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected card account posted 60, got %s", posted)
	}
	settled, err := f.ledger.Balance(context.Background(), f.settlement.ID)
	if err != nil {
		t.Fatalf("settlement balance: %v", err)
	}
	if !settled.Equal(decimal.NewFromInt(40)) {
		t.Fatalf("expected settlement 40, got %s", settled)
	}
}

func TestClearingSupportsMultiClearingPartials(t *testing.T) {
	f := newClearingFixture(t, "100")
	authorizeAndApprove(t, f, "auth-1", "40")

	first, err := f.decisions.Clear(context.Background(), clearingRequest(f, "clear-1", "25", "000001", "rrn-auth-1"))
	if err != nil {
		t.Fatalf("first clear: %v", err)
	}
	if first.Status != issuing.ClearingStatusPartiallyCleared {
		t.Fatalf("expected partial clearing, got %+v", first)
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected available 60 after partial capture, got %s", available)
	}

	second, err := f.decisions.Clear(context.Background(), clearingRequest(f, "clear-2", "15", "000001", "rrn-auth-1"))
	if err != nil {
		t.Fatalf("second clear: %v", err)
	}
	if second.Status != issuing.ClearingStatusCleared {
		t.Fatalf("expected final clearing, got %+v", second)
	}
	posted, err := f.ledger.Balance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("posted balance: %v", err)
	}
	if !posted.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected posted 60, got %s", posted)
	}
}

func TestClearingRecordsAmountMismatch(t *testing.T) {
	f := newClearingFixture(t, "100")
	authorizeAndApprove(t, f, "auth-1", "40")

	record, err := f.decisions.Clear(context.Background(), clearingRequest(f, "clear-1", "45", "000001", "rrn-auth-1"))
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if record.Status != issuing.ClearingStatusCleared || !record.MismatchAmount.Equal(decimal.NewFromInt(5)) {
		t.Fatalf("expected mismatch 5 recorded, got %+v", record)
	}
	settled, err := f.ledger.Balance(context.Background(), f.settlement.ID)
	if err != nil {
		t.Fatalf("settlement balance: %v", err)
	}
	if !settled.Equal(decimal.NewFromInt(40)) {
		t.Fatalf("expected capture capped at remaining hold 40, got %s", settled)
	}
}

func TestClearingForcePostsWithoutAuthorization(t *testing.T) {
	f := newClearingFixture(t, "100")
	record, err := f.decisions.Clear(context.Background(), clearingRequest(f, "clear-1", "30", "009999", "rrn-unknown"))
	if err != nil {
		t.Fatalf("force post clear: %v", err)
	}
	if record.Status != issuing.ClearingStatusForcePosted || !record.ForcePost || record.AuthorizationID != "" {
		t.Fatalf("unexpected force post record: %+v", record)
	}
	posted, err := f.ledger.Balance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("posted balance: %v", err)
	}
	if !posted.Equal(decimal.NewFromInt(70)) {
		t.Fatalf("expected direct debit to posted 70, got %s", posted)
	}
}

func TestClearingAfterReversalForcePostsLinked(t *testing.T) {
	f := newClearingFixture(t, "100")
	authorization := authorizeAndApprove(t, f, "auth-1", "40")
	if _, err := f.decisions.Reverse(context.Background(), authorization.ID); err != nil {
		t.Fatalf("reverse: %v", err)
	}

	record, err := f.decisions.Clear(context.Background(), clearingRequest(f, "clear-1", "40", "000001", "rrn-auth-1"))
	if err != nil {
		t.Fatalf("late clear: %v", err)
	}
	if record.Status != issuing.ClearingStatusForcePosted || record.AuthorizationID != authorization.ID {
		t.Fatalf("expected linked force post, got %+v", record)
	}
	posted, err := f.ledger.Balance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("posted balance: %v", err)
	}
	if !posted.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("expected posted 60, got %s", posted)
	}
}

func TestClearingReplayIsIdempotent(t *testing.T) {
	f := newClearingFixture(t, "100")
	authorizeAndApprove(t, f, "auth-1", "40")

	first, err := f.decisions.Clear(context.Background(), clearingRequest(f, "clear-1", "40", "000001", "rrn-auth-1"))
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	replay, err := f.decisions.Clear(context.Background(), clearingRequest(f, "clear-1", "40", "000001", "rrn-auth-1"))
	if err != nil {
		t.Fatalf("replay clear: %v", err)
	}
	if replay.ID != first.ID {
		t.Fatalf("expected idempotent replay, got %+v vs %+v", replay, first)
	}
	settled, err := f.ledger.Balance(context.Background(), f.settlement.ID)
	if err != nil {
		t.Fatalf("settlement balance: %v", err)
	}
	if !settled.Equal(decimal.NewFromInt(40)) {
		t.Fatalf("expected single capture, settlement %s", settled)
	}

	conflict := clearingRequest(f, "clear-1", "41", "000001", "rrn-auth-1")
	if _, err := f.decisions.Clear(context.Background(), conflict); !errors.Is(err, issuing.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
}
