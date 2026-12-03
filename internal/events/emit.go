package events

import (
	"context"
	"log/slog"
	"time"
)

// Emitter is the module-facing emission port. Domain modules emit lifecycle
// events after their state transitions commit; the outbox row is durable
// before the dispatcher ever sees it, and the dispatcher's at-least-once
// delivery takes over from there.
//
// Honest limitation: emission is post-commit, not transactional with the
// state change — the modules' transitions span multiple ledger transactions
// already, so full atomicity would require threading one transaction through
// every store. A crash in the narrow window between commit and enqueue loses
// the event; enqueue failures are logged with the full payload so operators
// can replay. Reconciliation is the safety net for the money movement itself.
type Emitter struct {
	outbox *SQLOutbox
}

func NewEmitter(outbox *SQLOutbox) *Emitter {
	return &Emitter{outbox: outbox}
}

// Emit enqueues a domain event. Nil-safe: services without a configured
// outbox skip emission, keeping tests and minimal deployments simple.
func (e *Emitter) Emit(ctx context.Context, eventType, aggregateType, aggregateID string, payload map[string]any) {
	if e == nil || e.outbox == nil {
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	if _, err := e.outbox.Enqueue(ctx, Event{
		Type:          eventType,
		AggregateType: aggregateType,
		AggregateID:   aggregateID,
		Payload:       payload,
		OccurredAt:    time.Now().UTC(),
	}); err != nil {
		slog.Error("domain event emission failed — operator replay required",
			"type", eventType, "aggregate", aggregateType+"/"+aggregateID, "payload", payload, "error", err)
	}
}
