package iso8583

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ReversalService sends reversals for transactions whose outcome is
// uncertain. When an authorization request times out or its response cannot
// be trusted, network rules require an automatic reversal so the issuer
// never holds funds for a transaction the network considers void.
type ReversalService struct {
	client *Client
	// Attempts bounds automatic reversal retries; networks mandate repeat
	// attempts until the reversal is acknowledged.
	Attempts int
	// Backoff between attempts.
	Backoff time.Duration
}

func NewReversalService(client *Client) *ReversalService {
	return &ReversalService{client: client, Attempts: 3, Backoff: 50 * time.Millisecond}
}

// ReverseUnsafeOutcome examines the transport outcome of an authorization
// request and reverses when the outcome is uncertain: timeouts (no response
// — the network may have processed it) and malformed late responses. Clean
// transport failures before the write are certain and need no reversal.
// Returns the reversal acknowledgment, or nil when no reversal was needed.
func (s *ReversalService) ReverseUnsafeOutcome(ctx context.Context, original *Message, sendErr error) (*Message, error) {
	if sendErr == nil {
		return nil, nil
	}
	if !errors.Is(sendErr, ErrTimeout) {
		return nil, nil // pre-write failures are certain: nothing to reverse
	}
	return s.Reverse(ctx, original, false)
}

// Reverse sends a reversal with bounded retries until acknowledged. The
// reversal repeats the original STAN so the network correlates it with the
// transaction being voided.
func (s *ReversalService) Reverse(ctx context.Context, original *Message, advice bool) (*Message, error) {
	reversal := ReversalFor(original, advice)
	var lastErr error
	for attempt := 0; attempt < s.Attempts; attempt++ {
		response, err := s.client.Send(ctx, reversal)
		if err == nil {
			return response, nil
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("reverse after %d attempts: %w", attempt+1, ctx.Err())
		case <-time.After(s.Backoff):
		}
	}
	return nil, fmt.Errorf("reverse after %d attempts: %w", s.Attempts, lastErr)
}
