package reconciliation_test

import (
	"context"
	"testing"
	"time"

	"full_card/internal/reconciliation"
)

func TestRunTreasuryFlagsUnfinalizedTransfersAndOrphanEvidence(t *testing.T) {
	f := newReconFixture(t)
	ctx := context.Background()
	start := time.Now().UTC().Add(-time.Hour)
	end := time.Now().UTC().Add(time.Hour)

	// a treasury transfer stuck awaiting finality
	if _, err := f.db.DB().ExecContext(ctx, `
		INSERT INTO assets (code, type, scale) VALUES ('USDC', 'CRYPTO', 6) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("create asset: %v", err)
	}
	if _, err := f.db.DB().ExecContext(ctx, `
		INSERT INTO treasury_transfers (idempotency_key, direction, asset_code, chain, network, amount, source_address, destination_address, status, request_hash, created_at)
		VALUES ('tt-1', 'OUTBOUND', 'USDC', 'ethereum', 'mainnet', 500, '0xabc', '0xdef', 'CONFIRMING', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', NOW())`); err != nil {
		t.Fatalf("insert transfer: %v", err)
	}
	// evidence nothing internal knows about
	if _, err := f.service.IngestEvidence(ctx, reconciliation.Evidence{
		IdempotencyKey: "ev-orphan-1", Source: "chainscan", Reference: "0xunknownhash", Amount: dec("300"), AssetCode: "USDC", OccurredAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("ingest evidence: %v", err)
	}

	run, err := f.service.RunTreasury(ctx, "treasury-run-1", start, end)
	if err != nil {
		t.Fatalf("run treasury recon: %v", err)
	}
	if run.Status != reconciliation.RunCompleted {
		t.Fatalf("status = %s error %s", run.Status, run.Error)
	}
	breaks, err := f.service.BreaksForRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("breaks: %v", err)
	}
	classifications := map[string]int{}
	for _, brk := range breaks {
		classifications[brk.Classification]++
	}
	if classifications[reconciliation.BreakUnconfirmedTransfer] != 1 {
		t.Fatalf("unconfirmed transfer breaks = %d, want 1: %+v", classifications[reconciliation.BreakUnconfirmedTransfer], breaks)
	}
	if classifications[reconciliation.BreakOrphanPayout] != 1 {
		t.Fatalf("orphan breaks = %d, want 1: %+v", classifications[reconciliation.BreakOrphanPayout], breaks)
	}
}

func TestRunTreasuryCleanWhenEvidenceMatchesChainHash(t *testing.T) {
	f := newReconFixture(t)
	ctx := context.Background()
	start := time.Now().UTC().Add(-time.Hour)
	end := time.Now().UTC().Add(time.Hour)
	if _, err := f.db.DB().ExecContext(ctx, `
		INSERT INTO assets (code, type, scale) VALUES ('USDC', 'CRYPTO', 6) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("create asset: %v", err)
	}
	if _, err := f.db.DB().ExecContext(ctx, `
		INSERT INTO treasury_transfers (idempotency_key, direction, asset_code, chain, network, amount, source_address, destination_address, status, chain_transaction_hash, request_hash, created_at)
		VALUES ('tt-2', 'OUTBOUND', 'USDC', 'ethereum', 'mainnet', 500, '0xabc', '0xdef', 'CONFIRMED', '0xchainhash1', 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', NOW())`); err != nil {
		t.Fatalf("insert transfer: %v", err)
	}
	if _, err := f.service.IngestEvidence(ctx, reconciliation.Evidence{
		IdempotencyKey: "ev-match-1", Source: "chainscan", Reference: "0xchainhash1", Amount: dec("500"), AssetCode: "USDC", OccurredAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("ingest evidence: %v", err)
	}
	run, err := f.service.RunTreasury(ctx, "treasury-run-2", start, end)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	breaks, err := f.service.BreaksForRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("breaks: %v", err)
	}
	if len(breaks) != 0 {
		t.Fatalf("expected clean run, got %+v", breaks)
	}
}
