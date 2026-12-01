package events_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"full_card/internal/database"
	"full_card/internal/events"
	"full_card/internal/testutil"
)

func newTestSQLOutbox(t *testing.T) (*events.SQLOutbox, database.Service) {
	t.Helper()

	db := database.NewWithDSN(testutil.StartPostgres(t))
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	if err := database.RunMigrations(context.Background(), db, "../../migrations"); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	return events.NewSQLOutbox(db.DB()), db
}

func testEvent() events.Event {
	return events.Event{
		Type:          "ledger.journal.posted",
		AggregateType: "journal_entry",
		AggregateID:   "journal-1",
		Payload:       map[string]any{"journal_id": "journal-1"},
		OccurredAt:    time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func TestSQLOutboxEnqueueClaimAndPublish(t *testing.T) {
	outbox, _ := newTestSQLOutbox(t)
	enqueued, err := outbox.Enqueue(context.Background(), testEvent())
	if err != nil {
		t.Fatalf("enqueue event: %v", err)
	}
	if enqueued.ID == "" || enqueued.Status != events.OutboxStatusPending || enqueued.Attempts != 0 {
		t.Fatalf("unexpected enqueued event: %+v", enqueued)
	}

	claimed, err := outbox.ClaimPending(context.Background(), 10)
	if err != nil {
		t.Fatalf("claim pending events: %v", err)
	}
	if len(claimed) != 1 || claimed[0].ID != enqueued.ID || claimed[0].Attempts != 1 {
		t.Fatalf("unexpected claimed events: %+v", claimed)
	}
	if claimed[0].Payload["journal_id"] != "journal-1" {
		t.Fatalf("unexpected payload: %+v", claimed[0].Payload)
	}

	published, err := outbox.MarkPublished(context.Background(), enqueued.ID)
	if err != nil {
		t.Fatalf("mark published: %v", err)
	}
	if published.Status != events.OutboxStatusPublished || published.PublishedAt == nil {
		t.Fatalf("unexpected published event: %+v", published)
	}
}

func TestSQLOutboxMarkFailed(t *testing.T) {
	outbox, _ := newTestSQLOutbox(t)
	enqueued, err := outbox.Enqueue(context.Background(), testEvent())
	if err != nil {
		t.Fatalf("enqueue event: %v", err)
	}

	failed, err := outbox.MarkFailed(context.Background(), enqueued.ID, "provider timeout")
	if err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	if failed.Status != events.OutboxStatusFailed || failed.LastError != "provider timeout" {
		t.Fatalf("unexpected failed event: %+v", failed)
	}
}

func TestSQLOutboxRejectsInvalidPayload(t *testing.T) {
	outbox, _ := newTestSQLOutbox(t)
	event := testEvent()
	event.Payload = map[string]any{"bad": func() {}}

	if _, err := outbox.Enqueue(context.Background(), event); !errors.Is(err, events.ErrInvalidPayload) {
		t.Fatalf("expected ErrInvalidPayload, got %v", err)
	}
}

func TestSQLOutboxEnqueueTxRollsBackWithTransaction(t *testing.T) {
	outbox, db := newTestSQLOutbox(t)
	rollback := errors.New("rollback transaction")
	var eventID string

	err := db.DB().RunInTx(context.Background(), nil, func(ctx context.Context, tx bun.Tx) error {
		event, err := outbox.EnqueueTx(ctx, tx, testEvent())
		if err != nil {
			return err
		}
		eventID = event.ID
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("expected rollback error, got %v", err)
	}

	if _, err := outbox.Get(context.Background(), eventID); !errors.Is(err, events.ErrNotFound) {
		t.Fatalf("expected rolled-back event to be absent, got %v", err)
	}
}
