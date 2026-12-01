package tax

import (
	"context"
	"errors"
	"testing"
)

func TestStarterEngineReturnsNotImplemented(t *testing.T) {
	_, err := StarterEngine{}.Calculate(context.Background(), Context{})
	if !errors.Is(err, ErrNotImplemented) {
		t.Fatalf("expected ErrNotImplemented, got %v", err)
	}
}
