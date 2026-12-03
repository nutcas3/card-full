package issuing

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var ErrInvalidAuthorizationState = errors.New("invalid authorization state")

func (s *DecisionService) Reverse(ctx context.Context, authorizationID string) (Authorization, error) {
	authorization, err := authorizationByID(ctx, s.db, authorizationID)
	if err != nil {
		return Authorization{}, err
	}
	if authorization.Status == AuthorizationStatusReversed {
		return authorization, nil
	}
	if authorization.Status != AuthorizationStatusApproved {
		return Authorization{}, fmt.Errorf("%w: cannot reverse authorization in status %s", ErrInvalidAuthorizationState, authorization.Status)
	}
	if authorization.HoldID != "" {
		if _, err := s.ledger.ReleaseHold(ctx, authorization.HoldID); err != nil {
			return Authorization{}, fmt.Errorf("release authorization hold: %w", err)
		}
	}
	updated, transitioned, err := transitionAuthorizationStatus(ctx, s.db, authorization.ID, AuthorizationStatusApproved, AuthorizationStatusReversed)
	if err != nil {
		return Authorization{}, err
	}
	if transitioned {
		return updated, nil
	}
	current, err := authorizationByID(ctx, s.db, authorization.ID)
	if err != nil {
		return Authorization{}, err
	}
	if current.Status == AuthorizationStatusReversed {
		return current, nil
	}
	return Authorization{}, fmt.Errorf("%w: authorization %s moved to %s during reversal", ErrInvalidAuthorizationState, authorization.ID, current.Status)
}

func (s *DecisionService) ExpireAuthorizations(ctx context.Context, now time.Time) ([]Authorization, error) {
	candidates, err := expirableAuthorizations(ctx, s.db, now)
	if err != nil {
		return nil, err
	}
	expired := make([]Authorization, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.HoldID != "" {
			if _, err := s.ledger.ReleaseHold(ctx, candidate.HoldID); err != nil {
				return expired, fmt.Errorf("release expired authorization hold %s: %w", candidate.ID, err)
			}
		}
		updated, transitioned, err := transitionAuthorizationStatus(ctx, s.db, candidate.ID, AuthorizationStatusApproved, AuthorizationStatusExpired)
		if err != nil {
			return expired, err
		}
		if transitioned {
			expired = append(expired, updated)
		}
	}
	return expired, nil
}

// ReverseByNetworkReference reverses the authorization matching a network
// reversal's STAN/RRN, the only correlation inbound reversals carry.
func (s *DecisionService) ReverseByNetworkReference(ctx context.Context, cardID, stan, rrn string) error {
	authorization, err := authorizationByNetworkReference(ctx, s.db, cardID, stan, rrn)
	if err != nil {
		return err
	}
	_, err = s.Reverse(ctx, authorization.ID)
	if err != nil && errors.Is(err, ErrInvalidAuthorizationState) {
		return nil // already reversed or cleared — network retries converge
	}
	return err
}
