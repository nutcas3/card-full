package issuing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/issuing"
)

func TestReverseApprovedAuthorizationReleasesHold(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "100")
	authorization, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "40"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}

	reversed, err := f.decisions.Reverse(context.Background(), authorization.ID)
	if err != nil {
		t.Fatalf("reverse: %v", err)
	}
	if reversed.Status != issuing.AuthorizationStatusReversed {
		t.Fatalf("expected REVERSED, got %+v", reversed)
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("expected hold released after reversal, available %s", available)
	}

	replay, err := f.decisions.Reverse(context.Background(), authorization.ID)
	if err != nil {
		t.Fatalf("reverse replay: %v", err)
	}
	if replay.ID != reversed.ID || replay.Status != issuing.AuthorizationStatusReversed {
		t.Fatalf("expected idempotent reversal, got %+v", replay)
	}
}

func TestReverseDeclinedAuthorizationIsRejected(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "10")
	authorization, err := f.decisions.Authorize(context.Background(), authRequest(f, "auth-1", "40"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if authorization.Status != issuing.AuthorizationStatusDeclined {
		t.Fatalf("expected decline, got %+v", authorization)
	}
	if _, err := f.decisions.Reverse(context.Background(), authorization.ID); !errors.Is(err, issuing.ErrInvalidAuthorizationState) {
		t.Fatalf("expected ErrInvalidAuthorizationState, got %v", err)
	}
}

func TestExpireAuthorizationsReleasesHolds(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "100")
	request := authRequest(f, "auth-1", "40")
	expiry := time.Now().UTC().Add(time.Hour)
	request.ExpiresAt = &expiry
	authorization, err := f.decisions.Authorize(context.Background(), request)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if authorization.Status != issuing.AuthorizationStatusApproved {
		t.Fatalf("expected approval, got %+v", authorization)
	}

	beforeExpiry, err := f.decisions.ExpireAuthorizations(context.Background(), time.Now().UTC())
	if err != nil {
		t.Fatalf("expire before deadline: %v", err)
	}
	if len(beforeExpiry) != 0 {
		t.Fatalf("expected no expiry before deadline, got %+v", beforeExpiry)
	}

	expired, err := f.decisions.ExpireAuthorizations(context.Background(), expiry.Add(time.Minute))
	if err != nil {
		t.Fatalf("expire authorizations: %v", err)
	}
	if len(expired) != 1 || expired[0].ID != authorization.ID || expired[0].Status != issuing.AuthorizationStatusExpired {
		t.Fatalf("unexpected expired authorizations: %+v", expired)
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("expected hold released after expiry, available %s", available)
	}

	secondRun, err := f.decisions.ExpireAuthorizations(context.Background(), expiry.Add(time.Minute))
	if err != nil {
		t.Fatalf("second expiry run: %v", err)
	}
	if len(secondRun) != 0 {
		t.Fatalf("expected second run to be a no-op, got %+v", secondRun)
	}
}

func TestReverseExpiredAuthorizationIsRejected(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "100")
	request := authRequest(f, "auth-1", "40")
	expiry := time.Now().UTC().Add(time.Hour)
	request.ExpiresAt = &expiry
	authorization, err := f.decisions.Authorize(context.Background(), request)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if _, err := f.decisions.ExpireAuthorizations(context.Background(), expiry.Add(time.Minute)); err != nil {
		t.Fatalf("expire: %v", err)
	}
	if _, err := f.decisions.Reverse(context.Background(), authorization.ID); !errors.Is(err, issuing.ErrInvalidAuthorizationState) {
		t.Fatalf("expected ErrInvalidAuthorizationState, got %v", err)
	}
}
