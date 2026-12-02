package reconciliation_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/acquiring"
	"full_card/internal/cardholder"
	"full_card/internal/database"
	"full_card/internal/ledger"
	"full_card/internal/reconciliation"
	"full_card/internal/testutil"
)

func dec(value string) decimal.Decimal {
	parsed, err := decimal.NewFromString(value)
	if err != nil {
		panic(err)
	}
	return parsed
}

type sequencedAuthorizer struct {
	counter int
}

func (a *sequencedAuthorizer) Authorize(_ context.Context, _ acquiring.AuthorizeRequest) (acquiring.AuthorizationOutcome, error) {
	a.counter++
	return acquiring.AuthorizationOutcome{
		Approved: true, ResponseCode: "00", ApprovalCode: "A12345",
		STAN: fmt.Sprintf("%06d", a.counter), RRN: fmt.Sprintf("RRN%06d", a.counter),
	}, nil
}

type reconFixture struct {
	db         database.Service
	service    *reconciliation.Service
	acquiring  *acquiring.Service
	merchant   acquiring.Merchant
	receivable ledger.Account
}

func newReconFixture(t *testing.T) reconFixture {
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
	ctx := context.Background()
	ledgerService := ledger.NewSQLService(db.DB())
	if _, err := ledgerService.CreateAsset(ctx, ledger.Asset{Code: "KES", Type: ledger.AssetTypeFiat, Scale: 2}); err != nil {
		t.Fatalf("create asset: %v", err)
	}
	create := func(class ledger.AccountClass, normal ledger.NormalBalance) ledger.Account {
		account, err := ledgerService.CreateAccount(ctx, ledger.Account{Class: class, NormalBalance: normal, AssetCode: "KES"})
		if err != nil {
			t.Fatalf("create account: %v", err)
		}
		return account
	}
	settleAccount := create(ledger.AccountClassLiability, ledger.NormalBalanceCredit)
	receivable := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit)
	revenue := create(ledger.AccountClassRevenue, ledger.NormalBalanceCredit)
	suspense := create(ledger.AccountClassSuspense, ledger.NormalBalanceDebit)

	parties := cardholder.NewSQLStore(db.DB())
	party, err := parties.CreateParty(ctx, cardholder.CreatePartyInput{Type: cardholder.PartyTypeMerchant, LegalName: "Mart", Country: "KE", Resident: true})
	if err != nil {
		t.Fatalf("create party: %v", err)
	}
	merchantStore := acquiring.NewSQLStore(db.DB())
	merchant, err := merchantStore.CreateMerchant(ctx, acquiring.CreateMerchantInput{
		PartyID: party.ID, Code: "mart", MCC: "5411", Country: "KE",
		SettlementAccountID: settleAccount.ID, ReserveRate: decimal.Zero,
	})
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	if _, err := merchantStore.UpdateMerchantStatus(ctx, merchant.ID, acquiring.MerchantStatusActive); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if _, err := merchantStore.CreateFeeSchedule(ctx, merchant.ID, acquiring.CreateFeeScheduleInput{
		Version: 1, EffectiveFrom: time.Now().UTC().Add(-time.Hour),
		MDRRate: dec("0.029"), FixedFee: dec("10"), InterchangeRate: dec("0.018"), SchemeRate: dec("0.002"), GatewayFixed: dec("5"),
	}); err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	acquiringService := acquiring.NewService(db.DB(), merchantStore, ledgerService, &sequencedAuthorizer{}, nil, nil, acquiring.AcquirerAccounts{
		SchemeReceivableAccountID: receivable.ID, RevenueAccountID: revenue.ID, TaxLiabilityAccountID: create(ledger.AccountClassLiability, ledger.NormalBalanceCredit).ID,
	})
	return reconFixture{
		db: db, service: reconciliation.NewService(db.DB(), suspense.ID),
		acquiring: acquiringService, merchant: merchant, receivable: receivable,
	}
}

func captureFor(t *testing.T, f reconFixture, key, amount string) acquiring.Transaction {
	t.Helper()
	txn, err := f.acquiring.Authorize(context.Background(), acquiring.AuthorizeRequest{
		IdempotencyKey: "auth-" + key, MerchantID: f.merchant.ID, Amount: dec(amount), Currency: "KES", CardTokenRef: "tok",
	})
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	captured, err := f.acquiring.Capture(context.Background(), acquiring.CaptureRequest{
		IdempotencyKey: "cap-" + key, TransactionID: txn.ID, Amount: dec(amount),
	})
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	return captured
}

func presentment(stan, rrn, merchantCode, amount string) string {
	return fmt.Sprintf(`{"stan":%q,"rrn":%q,"approval_code":"A","merchant_code":%q,"amount":%q,"currency":"KES","occurred_at":%q}`,
		stan, rrn, merchantCode, amount, time.Now().UTC().Format(time.RFC3339))
}

func ingest(t *testing.T, f reconFixture, key string, entries ...string) {
	t.Helper()
	data := []byte("[" + join(entries) + "]")
	if _, err := f.acquiring.IngestClearingFile(context.Background(), acquiring.IngestClearingRequest{
		IdempotencyKey: key, Source: "scheme-sim", Format: "json", Data: data,
	}); err != nil {
		t.Fatalf("ingest clearing: %v", err)
	}
}

func join(parts []string) string {
	out := ""
	for index, part := range parts {
		if index > 0 {
			out += ","
		}
		out += part
	}
	return out
}

func period() (time.Time, time.Time) {
	return time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(time.Hour)
}

func breaksByClass(breaks []reconciliation.Break) map[string][]reconciliation.Break {
	out := map[string][]reconciliation.Break{}
	for _, brk := range breaks {
		out[brk.Classification] = append(out[brk.Classification], brk)
	}
	return out
}

func TestReconCleanRunProducesNoBreaks(t *testing.T) {
	f := newReconFixture(t)
	txn := captureFor(t, f, "1", "1000.00")
	ingest(t, f, "clear-1", presentment(txn.STAN, txn.RRN, "mart", "1000.00"))
	start, end := period()
	run, err := f.service.RunAcquiring(context.Background(), "run-1", start, end)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Status != reconciliation.RunCompleted {
		t.Fatalf("status = %s, want COMPLETED (%s)", run.Status, run.Error)
	}
	breaks, err := f.service.BreaksForRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("breaks: %v", err)
	}
	if len(breaks) != 0 {
		t.Fatalf("expected no breaks, got %+v", breaks)
	}
	if run.InternalCount != 1 || run.ExternalCount != 1 {
		t.Fatalf("counts internal=%d external=%d, want 1/1", run.InternalCount, run.ExternalCount)
	}
}

func TestReconClassifiesVarianceDuplicateUnmatchedAndMissing(t *testing.T) {
	f := newReconFixture(t)
	first := captureFor(t, f, "1", "1000.00") // will be variance (presentment exceeds)
	captureFor(t, f, "2", "500.00")           // never cleared → missing clearing
	ingest(t, f, "clear-1",
		presentment(first.STAN, first.RRN, "mart", "1250.00"),      // exceeds the 1000 capture → variance
		presentment("999999", "RRN999999", "ghost-mart", "100.00"), // unknown merchant → unmatched
	)
	start, end := period()
	run, err := f.service.RunAcquiring(context.Background(), "run-1", start, end)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	breaks, err := f.service.BreaksForRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("breaks: %v", err)
	}
	byClass := breaksByClass(breaks)
	if len(byClass[reconciliation.BreakAmountMismatch]) != 1 {
		t.Errorf("expected 1 amount mismatch, got %d", len(byClass[reconciliation.BreakAmountMismatch]))
	}
	if len(byClass[reconciliation.BreakMissingLedgerEntry]) != 1 {
		t.Errorf("expected 1 missing ledger entry, got %d", len(byClass[reconciliation.BreakMissingLedgerEntry]))
	}
	if len(byClass[reconciliation.BreakMissingClearing]) == 0 {
		t.Error("expected at least 1 missing clearing break for unclean capture volume")
	}
}

func TestReconFlagsDuplicateSettlement(t *testing.T) {
	f := newReconFixture(t)
	txn := captureFor(t, f, "1", "1000.00")
	ingest(t, f, "clear-1", presentment(txn.STAN, txn.RRN, "mart", "1000.00"))
	ingest(t, f, "clear-2", presentment(txn.STAN, txn.RRN, "mart", "1000.00"))
	start, end := period()
	run, err := f.service.RunAcquiring(context.Background(), "run-1", start, end)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	breaks, _ := f.service.BreaksForRun(context.Background(), run.ID)
	byClass := breaksByClass(breaks)
	if len(byClass[reconciliation.BreakDuplicateSettlement]) != 1 {
		t.Fatalf("expected 1 duplicate settlement break, got %d (%+v)", len(byClass[reconciliation.BreakDuplicateSettlement]), breaks)
	}
}

func TestReconEvidenceMatchingOrphansAndUnconfirmed(t *testing.T) {
	f := newReconFixture(t)
	if _, err := f.service.IngestEvidence(context.Background(), reconciliation.Evidence{
		IdempotencyKey: "ev-1", Source: "BANK_STATEMENT", Reference: "no-such-payout",
		Amount: dec("100.00"), AssetCode: "KES", OccurredAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("ingest evidence: %v", err)
	}
	start, end := period()
	run, err := f.service.RunAcquiring(context.Background(), "run-1", start, end)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	breaks, _ := f.service.BreaksForRun(context.Background(), run.ID)
	byClass := breaksByClass(breaks)
	if len(byClass[reconciliation.BreakOrphanPayout]) != 1 {
		t.Fatalf("expected 1 orphan payout break, got %d", len(byClass[reconciliation.BreakOrphanPayout]))
	}
}

func TestReconBreakResolutionIsIdempotent(t *testing.T) {
	f := newReconFixture(t)
	captureFor(t, f, "1", "1000.00")
	start, end := period()
	run, err := f.service.RunAcquiring(context.Background(), "run-1", start, end)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	breaks, _ := f.service.BreaksForRun(context.Background(), run.ID)
	if len(breaks) == 0 {
		t.Fatal("expected at least one break")
	}
	resolved, err := f.service.ResolveBreak(context.Background(), breaks[0].ID, "investigated: network retransmission, no action", "")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Status != "RESOLVED" {
		t.Fatalf("status = %s, want RESOLVED", resolved.Status)
	}
	again, err := f.service.ResolveBreak(context.Background(), breaks[0].ID, "duplicate resolution attempt", "")
	if err != nil {
		t.Fatalf("second resolve: %v", err)
	}
	if again.Resolution != "investigated: network retransmission, no action" {
		t.Fatal("resolution must not be overwritten once resolved")
	}
}

func TestReconRunIsIdempotent(t *testing.T) {
	f := newReconFixture(t)
	start, end := period()
	first, err := f.service.RunAcquiring(context.Background(), "run-1", start, end)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	second, err := f.service.RunAcquiring(context.Background(), "run-1", start, end)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if second.ID != first.ID {
		t.Fatal("expected replay to return original run")
	}
}
