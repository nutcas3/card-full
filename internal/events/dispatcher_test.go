package events_test

import (
	"context"
	"testing"
	"time"

	"full_card/internal/database"
	"full_card/internal/events"
	"full_card/internal/testutil"
)

func newOutboxFixture(t *testing.T) (*events.SQLOutbox, func()) {
	t.Helper()
	db := database.NewWithDSN(testutil.StartPostgres(t))
	if err := database.RunMigrations(context.Background(), db, "../../migrations"); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	return events.NewSQLOutbox(db.DB()), func() { _ = db.Close() }
}

func publishUntil(t *testing.T, publisher *events.FailingPublisher, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(publisher.Succeeded()) >= want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("published %d events, want %d", len(publisher.Succeeded()), want)
}

func TestDispatcherPublishesPendingEvents(t *testing.T) {
	outbox, cleanup := newOutboxFixture(t)
	defer cleanup()
	ctx := context.Background()
	if _, err := outbox.Enqueue(ctx, events.Event{Type: "payout.settled", AggregateType: "payout", AggregateID: "p1", Payload: map[string]any{"amount": "100"}}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	publisher := &events.FailingPublisher{Failures: map[string]int{}}
	dispatcher := events.NewDispatcher(outbox, publisher)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go dispatcher.Run(runCtx)
	publishUntil(t, publisher, 1)
	event := publisher.Succeeded()[0]
	if event.Type != "payout.settled" {
		t.Fatalf("type = %s", event.Type)
	}
}

func TestDispatcherRetriesAndEventuallyPublishes(t *testing.T) {
	outbox, cleanup := newOutboxFixture(t)
	defer cleanup()
	ctx := context.Background()
	event, err := outbox.Enqueue(ctx, events.Event{Type: "transfer.confirmed", AggregateID: "t1", Payload: map[string]any{}})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	publisher := &events.FailingPublisher{Failures: map[string]int{event.ID: 2}}
	dispatcher := events.NewDispatcher(outbox, publisher)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go dispatcher.Run(runCtx)
	publishUntil(t, publisher, 1)
}

func TestDispatcherCapsExhaustedEvents(t *testing.T) {
	outbox, cleanup := newOutboxFixture(t)
	defer cleanup()
	ctx := context.Background()
	event, err := outbox.Enqueue(ctx, events.Event{Type: "poison", AggregateID: "x", Payload: map[string]any{}})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	publisher := &events.FailingPublisher{Failures: map[string]int{event.ID: 100}}
	dispatcher := events.NewDispatcher(outbox, publisher)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go dispatcher.Run(runCtx)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		loaded, err := outbox.Get(ctx, event.ID)
		if err == nil && string(loaded.Status) == "FAILED" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("event never marked FAILED after exhausting attempts")
}
