package ledger_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"full_card/internal/ledger"
)

func TestSQLServiceRejectsInvalidPostingWithoutPartialJournal(t *testing.T) {
	service, db := newTestLedger(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.New(12345, -4))

	if _, err := service.PostJournal(context.Background(), entry, postings); !errors.Is(err, ledger.ErrInvalidAmount) {
		t.Fatalf("expected ErrInvalidAmount, got %v", err)
	}

	var count int
	if err := db.DB().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM journal_entries WHERE idempotency_key = ?`, entry.IdempotencyKey).Scan(&count); err != nil {
		t.Fatalf("count journal entries: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected invalid posting transaction to roll back, found %d journals", count)
	}
}

func TestSQLServiceLedgerHistoryIsImmutable(t *testing.T) {
	service, db := newTestLedger(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.NewFromInt(10))
	posted, err := service.PostJournal(context.Background(), entry, postings)
	if err != nil {
		t.Fatalf("post journal: %v", err)
	}

	if _, err := db.DB().ExecContext(context.Background(), `UPDATE journal_entries SET type = 'MUTATED' WHERE id = ?::uuid`, posted.ID); err == nil {
		t.Fatal("expected journal update to be rejected")
	}
	if _, err := db.DB().ExecContext(context.Background(), `DELETE FROM postings WHERE journal_entry_id = ?::uuid`, posted.ID); err == nil {
		t.Fatal("expected posting delete to be rejected")
	}

	loaded, loadedPostings, err := service.GetJournal(context.Background(), posted.ID)
	if err != nil {
		t.Fatalf("reload journal: %v", err)
	}
	if loaded.Type != entry.Type || len(loadedPostings) != 2 {
		t.Fatalf("ledger history changed despite immutability triggers: %+v %+v", loaded, loadedPostings)
	}
}

func TestSQLServiceConcurrentHoldsDoNotOverspend(t *testing.T) {
	service := newTestSQLService(t)
	cash := postCashBalance(t, service, decimal.NewFromInt(100))

	type result struct {
		hold ledger.Hold
		err  error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for index, key := range []string{"hold-concurrent-1", "hold-concurrent-2"} {
		wg.Add(1)
		go func(key string, index int) {
			defer wg.Done()
			input := testHoldInput(cash.ID, decimal.NewFromInt(70))
			input.IdempotencyKey = key
			input.ReferenceID = key
			hold, err := service.PlaceHold(context.Background(), input)
			results <- result{hold: hold, err: err}
		}(key, index)
	}
	wg.Wait()
	close(results)

	var successes, insufficient int
	for result := range results {
		if result.err == nil {
			successes++
			continue
		}
		if errors.Is(result.err, ledger.ErrInsufficientFunds) {
			insufficient++
			continue
		}
		t.Fatalf("unexpected concurrent hold error: %v", result.err)
	}
	if successes != 1 || insufficient != 1 {
		t.Fatalf("expected one successful hold and one insufficient-funds rejection, got %d/%d", successes, insufficient)
	}

	available, err := service.AvailableBalance(context.Background(), cash.ID)
	if err != nil {
		t.Fatalf("available balance: %v", err)
	}
	if !available.Equal(decimal.NewFromInt(30)) {
		t.Fatalf("expected available balance 30, got %s", available)
	}
}

func TestSQLServiceConcurrentDuplicateJournalPostsAreIdempotent(t *testing.T) {
	service := newTestSQLService(t)
	cash, revenue := createJournalAccounts(t, service)
	entry, postings := testJournalInput(cash.ID, revenue.ID, decimal.NewFromInt(10))

	const workers = 4
	ids := make(chan string, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			posted, err := service.PostJournal(context.Background(), entry, postings)
			if err != nil {
				errs <- err
				return
			}
			ids <- posted.ID
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent duplicate post failed: %v", err)
	}
	var first string
	count := 0
	for id := range ids {
		count++
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatalf("expected same journal id %s, got %s", first, id)
		}
	}
	if count != workers {
		t.Fatalf("expected %d successful posts, got %d", workers, count)
	}
}
