package acquiring_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"full_card/internal/acquiring"
)

func captureFor(t *testing.T, f serviceFixture, authKey, amount string) acquiring.Transaction {
	t.Helper()
	txn := authorizeFor(t, f, authKey, amount)
	captured, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{
		IdempotencyKey: "cap-" + authKey, TransactionID: txn.ID, Amount: dec(amount),
	})
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	return captured
}

func clearingJSON(entries ...string) []byte {
	out := "["
	for index, entry := range entries {
		if index > 0 {
			out += ","
		}
		out += entry
	}
	return []byte(out + "]")
}

func presentment(stan, rrn, merchantCode, amount string) string {
	return fmt.Sprintf(`{"stan":%q,"rrn":%q,"approval_code":"A12345","merchant_code":%q,"amount":%q,"currency":"KES","occurred_at":%q}`,
		stan, rrn, merchantCode, amount, time.Now().UTC().Format(time.RFC3339))
}

func ingestBatch(t *testing.T, f serviceFixture, key string, data []byte) acquiring.ClearingBatch {
	t.Helper()
	batch, err := f.service.IngestClearingFile(context.Background(), acquiring.IngestClearingRequest{
		IdempotencyKey: key, Source: "scheme-sim", Format: "json", Data: data,
	})
	if err != nil {
		t.Fatalf("ingest clearing: %v", err)
	}
	return batch
}

func recordsFor(t *testing.T, f serviceFixture, batchID string) []acquiring.ClearingRecord {
	t.Helper()
	records, err := f.service.ClearingRecords(context.Background(), batchID)
	if err != nil {
		t.Fatalf("load records: %v", err)
	}
	return records
}

func TestClearingMatchesCapturedPresentment(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := captureFor(t, f, "auth-1", "1000.00")
	batch := ingestBatch(t, f, "batch-1", clearingJSON(presentment("000001", "RRN0001", "example-mart", "1000.00")))
	if batch.Status != acquiring.ClearingBatchProcessed {
		t.Fatalf("batch status = %s, want PROCESSED (%s)", batch.Status, batch.Error)
	}
	records := recordsFor(t, f, batch.ID)
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	if records[0].Status != acquiring.ClearingMatched {
		t.Fatalf("record status = %s, want MATCHED (%s)", records[0].Status, records[0].Detail)
	}
	if records[0].TransactionID != txn.ID {
		t.Fatalf("linked transaction = %s, want %s", records[0].TransactionID, txn.ID)
	}
}

func TestClearingFlagsDuplicatePresentment(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	captureFor(t, f, "auth-1", "1000.00")
	ingestBatch(t, f, "batch-1", clearingJSON(presentment("000001", "RRN0001", "example-mart", "1000.00")))
	batch := ingestBatch(t, f, "batch-2", clearingJSON(presentment("000001", "RRN0001", "example-mart", "1000.00")))
	records := recordsFor(t, f, batch.ID)
	if records[0].Status != acquiring.ClearingDuplicate {
		t.Fatalf("record status = %s, want DUPLICATE", records[0].Status)
	}
}

func TestClearingFlagsVarianceWhenPresentmentExceedsCapture(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	captureFor(t, f, "auth-1", "1000.00")
	batch := ingestBatch(t, f, "batch-1", clearingJSON(presentment("000001", "RRN0001", "example-mart", "1250.00")))
	records := recordsFor(t, f, batch.ID)
	if records[0].Status != acquiring.ClearingVariance {
		t.Fatalf("record status = %s, want VARIANCE", records[0].Status)
	}
	if !records[0].VarianceAmount.Equal(dec("250.00")) {
		t.Fatalf("variance = %s, want 250.00", records[0].VarianceAmount)
	}
}

func TestClearingSupportsPartialPresentments(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	captureFor(t, f, "auth-1", "1000.00")
	batch := ingestBatch(t, f, "batch-1", clearingJSON(
		presentment("000001", "RRN0001", "example-mart", "400.00"),
		presentment("000001", "RRN0001", "example-mart", "600.00"),
	))
	records := recordsFor(t, f, batch.ID)
	for _, record := range records {
		if record.Status != acquiring.ClearingMatched {
			t.Fatalf("record %d status = %s, want MATCHED", record.Sequence, record.Status)
		}
	}
	duplicate := ingestBatch(t, f, "batch-2", clearingJSON(presentment("000001", "RRN0001", "example-mart", "100.00")))
	records = recordsFor(t, f, duplicate.ID)
	if records[0].Status != acquiring.ClearingDuplicate {
		t.Fatalf("after full clearing, status = %s, want DUPLICATE", records[0].Status)
	}
}

func TestClearingForcePostsPresentmentWithoutAuthorization(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	before, err := f.ledger.Balance(context.Background(), f.receivable.ID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	batch := ingestBatch(t, f, "batch-1", clearingJSON(presentment("009999", "RRN9999", "example-mart", "500.00")))
	records := recordsFor(t, f, batch.ID)
	if records[0].Status != acquiring.ClearingForcePosted {
		t.Fatalf("record status = %s, want FORCE_POSTED (%s)", records[0].Status, records[0].Detail)
	}
	if records[0].TransactionID == "" {
		t.Fatal("force-posted record must link the created transaction")
	}
	after, err := f.ledger.Balance(context.Background(), f.receivable.ID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	// net settlement for 500: gross - interchange(9) - scheme(1) = 490
	expected := before.Add(dec("490"))
	if !after.Equal(expected) {
		t.Fatalf("scheme receivable = %s, want %s — force post must move money", after, expected)
	}
}

func TestClearingFlagsUnknownMerchant(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	batch := ingestBatch(t, f, "batch-1", clearingJSON(presentment("000001", "RRN0001", "unknown-mart", "100.00")))
	records := recordsFor(t, f, batch.ID)
	if records[0].Status != acquiring.ClearingUnmatched {
		t.Fatalf("record status = %s, want UNMATCHED", records[0].Status)
	}
}

func TestClearingIngestionIsIdempotentAndDetectsConflict(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	data := clearingJSON(presentment("000001", "RRN0001", "example-mart", "100.00"))
	batch := ingestBatch(t, f, "batch-1", data)
	replay, err := f.service.IngestClearingFile(context.Background(), acquiring.IngestClearingRequest{
		IdempotencyKey: "batch-1", Source: "scheme-sim", Format: "json", Data: data,
	})
	if err != nil {
		t.Fatalf("replay ingest: %v", err)
	}
	if replay.ID != batch.ID {
		t.Fatal("expected replay to return the original batch")
	}
	conflicting := clearingJSON(presentment("000002", "RRN0002", "example-mart", "200.00"))
	if _, err := f.service.IngestClearingFile(context.Background(), acquiring.IngestClearingRequest{
		IdempotencyKey: "batch-1", Source: "scheme-sim", Format: "json", Data: conflicting,
	}); !errors.Is(err, acquiring.ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want idempotency conflict", err)
	}
}

func TestClearingParsesCSVFormat(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	captureFor(t, f, "auth-1", "1000.00")
	csvData := []byte("stan,rrn,approval_code,merchant_code,amount,currency,occurred_at\n" +
		"000001,RRN0001,A12345,example-mart,1000.00,KES," + time.Now().UTC().Format(time.RFC3339) + "\n")
	batch, err := f.service.IngestClearingFile(context.Background(), acquiring.IngestClearingRequest{
		IdempotencyKey: "batch-csv", Source: "scheme-sim", Format: "csv", Data: csvData,
	})
	if err != nil {
		t.Fatalf("ingest csv: %v", err)
	}
	records := recordsFor(t, f, batch.ID)
	if len(records) != 1 || records[0].Status != acquiring.ClearingMatched {
		t.Fatalf("csv record status = %+v, want MATCHED", records)
	}
}
