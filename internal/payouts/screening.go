package payouts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

var ErrScreeningFailed = errors.New("destination failed compliance screening")

// ListScreener is the reference compliance implementation: destination
// identifiers (account numbers, phone numbers, institution codes — any
// destination field) are matched case-insensitively against a deny list.
// Production deployments replace or front this with a sanctions provider
// adapter behind the same port; the list screener is the safety net that
// keeps obviously sanctioned destinations out even when the provider is
// unreachable — screening failure fails the payout, never silently passes.
type ListScreener struct {
	mu     sync.RWMutex
	denied map[string]string // normalized identifier -> reason
}

func NewListScreener(entries map[string]string) *ListScreener {
	screener := &ListScreener{denied: make(map[string]string, len(entries))}
	for identifier, reason := range entries {
		screener.denied[normalizeIdentifier(identifier)] = reason
	}
	return screener
}

func normalizeIdentifier(value string) string {
	return strings.ToUpper(strings.Join(strings.Fields(strings.TrimSpace(value)), ""))
}

// Deny adds an identifier at runtime — sanctions lists are updated without
// redeploying when new designations arrive.
func (s *ListScreener) Deny(identifier, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.denied[normalizeIdentifier(identifier)] = reason
}

func (s *ListScreener) ScreenDestination(_ context.Context, destination map[string]any) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for field, value := range destination {
		text, ok := value.(string)
		if !ok {
			continue
		}
		if reason, denied := s.denied[normalizeIdentifier(text)]; denied {
			return fmt.Errorf("%w: %s matches a denied identifier (%s)", ErrScreeningFailed, field, reason)
		}
	}
	return nil
}
