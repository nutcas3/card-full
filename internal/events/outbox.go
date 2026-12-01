package events

import (
	"context"
	"errors"
	"time"
)

type Event struct {
	ID          string         `json:"id"`
	Type        string         `json:"type"`
	AggregateID string         `json:"aggregate_id"`
	Payload     map[string]any `json:"payload"`
	OccurredAt  time.Time      `json:"occurred_at"`
}

type Publisher interface {
	Publish(ctx context.Context, event Event) error
}

var ErrNoPublisher = errors.New("no event publisher configured")

type NoopPublisher struct{}

func (NoopPublisher) Publish(context.Context, Event) error { return nil }
