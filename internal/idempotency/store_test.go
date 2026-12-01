package idempotency_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"full_card/internal/database"
	"full_card/internal/idempotency"
	"full_card/internal/testutil"
)

func newTestSQLStore(t *testing.T) *idempotency.SQLStore {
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
	return idempotency.NewSQLStore(db.DB())
}

func TestSQLStoreBeginCompleteAndReplay(t *testing.T) {
	store := newTestSQLStore(t)
	hash := idempotency.RequestHash([]byte(`{"amount":"10.00"}`))

	record, owned, err := store.Begin(context.Background(), "POST /api/v1/payouts", "7d3b5eb4-c982-4f3d-b4f1-cf80fd37b932", hash)
	if err != nil {
		t.Fatalf("begin record: %v", err)
	}
	if !owned || record.Status != idempotency.RecordStatusInProgress {
		t.Fatalf("unexpected begun record: owned=%v %+v", owned, record)
	}

	if _, owned, err := store.Begin(context.Background(), "POST /api/v1/payouts", "7d3b5eb4-c982-4f3d-b4f1-cf80fd37b932", hash); !errors.Is(err, idempotency.ErrInProgress) || owned {
		t.Fatalf("expected in-progress conflict, owned=%v err=%v", owned, err)
	}

	completed, err := store.Complete(context.Background(), record.Scope, record.Key, 201, []byte(`{"id":"payout-1"}`))
	if err != nil {
		t.Fatalf("complete record: %v", err)
	}
	if completed.Status != idempotency.RecordStatusCompleted || completed.ResponseStatus != 201 || completed.CompletedAt == nil {
		t.Fatalf("unexpected completed record: %+v", completed)
	}
	var responseBody map[string]string
	if err := json.Unmarshal(completed.ResponseBody, &responseBody); err != nil || responseBody["id"] != "payout-1" {
		t.Fatalf("unexpected response body %s: %v", completed.ResponseBody, err)
	}

	replay, owned, err := store.Begin(context.Background(), record.Scope, record.Key, hash)
	if err != nil {
		t.Fatalf("replay completed record: %v", err)
	}
	if owned || replay.Status != idempotency.RecordStatusCompleted || replay.ResponseStatus != 201 {
		t.Fatalf("unexpected replay record: owned=%v %+v", owned, replay)
	}
}

func TestSQLStoreBeginRejectsDifferentPayload(t *testing.T) {
	store := newTestSQLStore(t)
	key := "7d3b5eb4-c982-4f3d-b4f1-cf80fd37b932"
	if _, _, err := store.Begin(context.Background(), "scope", key, idempotency.RequestHash([]byte("first"))); err != nil {
		t.Fatalf("begin record: %v", err)
	}

	if _, _, err := store.Begin(context.Background(), "scope", key, idempotency.RequestHash([]byte("second"))); !errors.Is(err, idempotency.ErrRequestConflict) {
		t.Fatalf("expected ErrRequestConflict, got %v", err)
	}
}

func TestSQLStoreFailIsVisibleOnReplay(t *testing.T) {
	store := newTestSQLStore(t)
	key := "7d3b5eb4-c982-4f3d-b4f1-cf80fd37b932"
	hash := idempotency.RequestHash([]byte("payload"))
	if _, _, err := store.Begin(context.Background(), "scope", key, hash); err != nil {
		t.Fatalf("begin record: %v", err)
	}
	failed, err := store.Fail(context.Background(), "scope", key)
	if err != nil {
		t.Fatalf("fail record: %v", err)
	}
	if failed.Status != idempotency.RecordStatusFailed {
		t.Fatalf("unexpected failed record: %+v", failed)
	}

	if _, _, err := store.Begin(context.Background(), "scope", key, hash); !errors.Is(err, idempotency.ErrFailed) {
		t.Fatalf("expected ErrFailed, got %v", err)
	}
}

func TestSQLStoreCompleteRejectsInvalidJSON(t *testing.T) {
	store := newTestSQLStore(t)
	key := "7d3b5eb4-c982-4f3d-b4f1-cf80fd37b932"
	if _, _, err := store.Begin(context.Background(), "scope", key, idempotency.RequestHash([]byte("payload"))); err != nil {
		t.Fatalf("begin record: %v", err)
	}
	if _, err := store.Complete(context.Background(), "scope", key, 200, []byte(`not-json`)); !errors.Is(err, idempotency.ErrInvalidRecord) {
		t.Fatalf("expected ErrInvalidRecord, got %v", err)
	}
}
