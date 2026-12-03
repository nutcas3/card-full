package events

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Dispatcher polls the outbox and publishes claimed events at-least-once:
// events are marked published only after the publisher succeeds, so a crash
// re-delivers. Retry uses backoff per event age with a maximum attempt cap;
// events exceeding the cap stay FAILED for operator intervention rather than
// retrying forever and blocking the queue.
type Dispatcher struct {
	outbox      *SQLOutbox
	publisher   Publisher
	batchSize   int
	interval    time.Duration
	maxAttempts int
}

func NewDispatcher(outbox *SQLOutbox, publisher Publisher) *Dispatcher {
	return &Dispatcher{outbox: outbox, publisher: publisher, batchSize: 50, interval: 200 * time.Millisecond, maxAttempts: 10}
}

// Run dispatches until the context cancels. Errors are logged and the loop
// continues — a poisoned batch must not stop the dispatcher.
func (d *Dispatcher) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		events, err := d.outbox.ClaimPending(ctx, d.batchSize)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error("outbox claim failed", "error", err)
			d.sleep(ctx)
			continue
		}
		for _, event := range events {
			if err := d.publisher.Publish(ctx, event); err != nil {
				// the persisted attempt count survives restarts; rows stay
				// PENDING so the next cycle retries naturally
				if event.Attempts >= d.maxAttempts {
					if _, markErr := d.outbox.MarkFailed(ctx, event.ID, fmt.Sprintf("exhausted %d attempts: %v", event.Attempts, err)); markErr != nil {
						slog.Error("outbox mark failed", "error", markErr)
					}
				} else {
					slog.Warn("outbox publish failed, will retry", "event", event.ID, "attempt", event.Attempts, "error", err)
				}
				continue
			}
			if _, err := d.outbox.MarkPublished(ctx, event.ID); err != nil {
				slog.Error("outbox mark published failed", "event", event.ID, "error", err)
			}
		}
		d.sleep(ctx)
	}
}

func (d *Dispatcher) sleep(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(d.interval):
	}
}

// LogPublisher is the default production publisher: structured log delivery.
// Webhook publishers layer on top without changing the dispatcher.
type LogPublisher struct{}

func (LogPublisher) Publish(_ context.Context, event Event) error {
	payload, _ := json.Marshal(map[string]any{
		"event_type":     event.Type,
		"aggregate_type": event.AggregateType,
		"aggregate_id":   event.AggregateID,
		"payload":        event.Payload,
	})
	slog.Info("domain event", "type", event.Type, "aggregate", event.AggregateID, "payload", string(payload))
	return nil
}

// FailingPublisher is a test helper failing a configurable number of times.
type FailingPublisher struct {
	mu        sync.Mutex
	Failures  map[string]int
	succeeded []Event
}

func (p *FailingPublisher) Publish(_ context.Context, event Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Failures[event.ID] > 0 {
		p.Failures[event.ID]--
		return fmt.Errorf("simulated publish failure")
	}
	p.succeeded = append(p.succeeded, event)
	return nil
}

func (p *FailingPublisher) Succeeded() []Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Event, len(p.succeeded))
	copy(out, p.succeeded)
	return out
}
