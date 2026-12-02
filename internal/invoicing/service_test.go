package invoicing_test

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"full_card/internal/cardholder"
	"full_card/internal/database"
	"full_card/internal/invoicing"
	"full_card/internal/ledger"
	"full_card/internal/testutil"
)

func dec(value string) decimal.Decimal {
	parsed, err := decimal.NewFromString(value)
	if err != nil {
		panic(err)
	}
	return parsed
}

type invoiceFixture struct {
	service    *invoicing.Service
	simulator  *invoicing.Simulator
	merchantID string
	db         database.Service
}

func newInvoiceFixture(t *testing.T) invoiceFixture {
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
	account, err := ledgerService.CreateAccount(ctx, ledger.Account{Class: ledger.AccountClassLiability, NormalBalance: ledger.NormalBalanceCredit, AssetCode: "KES"})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	parties := cardholder.NewSQLStore(db.DB())
	party, err := parties.CreateParty(ctx, cardholder.CreatePartyInput{Type: cardholder.PartyTypeMerchant, LegalName: "Mart", Country: "KE", Resident: true})
	if err != nil {
		t.Fatalf("create party: %v", err)
	}
	if _, err := db.DB().ExecContext(ctx, `
		INSERT INTO merchants (party_id, code, mcc, country, settlement_account_id, reserve_rate, status)
		VALUES (?::uuid, 'mart', '5411', 'KE', ?::uuid, 0, 'ACTIVE')`, party.ID, account.ID); err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	var merchantID string
	if err := db.DB().QueryRowContext(ctx, `SELECT id::text FROM merchants WHERE code = 'mart'`).Scan(&merchantID); err != nil {
		t.Fatalf("load merchant: %v", err)
	}
	simulator := invoicing.NewSimulator()
	return invoiceFixture{
		service: invoicing.NewService(db.DB(), simulator), simulator: simulator, merchantID: merchantID, db: db,
	}
}

func invoiceRequest(key string, lines ...invoicing.CreateLineInput) invoicing.CreateInvoiceRequest {
	return invoicing.CreateInvoiceRequest{
		IdempotencyKey: key,
		AssetCode:      "KES",
		CustomerTaxID:  "P051234567A",
		Lines:          lines,
	}
}

func createFor(t *testing.T, f invoiceFixture, request invoicing.CreateInvoiceRequest) invoicing.Invoice {
	t.Helper()
	request.MerchantID = f.merchantID
	invoice, err := f.service.Create(context.Background(), request)
	if err != nil {
		t.Fatalf("create invoice: %v", err)
	}
	return invoice
}

func TestInvoiceLifecycleThroughAuthorityAcceptance(t *testing.T) {
	f := newInvoiceFixture(t)
	invoice := createFor(t, f, invoiceRequest("inv-1",
		invoicing.CreateLineInput{Description: "gateway fees", Amount: dec("100.00"), TaxAmount: dec("16.00"), FeeReferenceType: "acquiring_capture", FeeReferenceID: "txn-1", TaxCalculationID: ""},
		invoicing.CreateLineInput{Description: "interchange pass-through", Amount: dec("18.00"), Exempt: true},
	))
	if invoice.Status != invoicing.StatusDraft {
		t.Fatalf("status = %s, want DRAFT", invoice.Status)
	}
	if !invoice.Total.Equal(dec("134.00")) {
		t.Fatalf("total = %s, want 134", invoice.Total)
	}
	finalized, err := f.service.Finalize(context.Background(), invoice.ID)
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if finalized.Status != invoicing.StatusFinalized {
		t.Fatalf("status = %s, want FINALIZED", finalized.Status)
	}
	if finalized.SequenceNumber != 1 {
		t.Fatalf("sequence = %d, want 1", finalized.SequenceNumber)
	}
	submitted, err := f.service.Submit(context.Background(), invoice.ID)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if submitted.Status != invoicing.StatusAccepted {
		t.Fatalf("status = %s, want ACCEPTED (%s)", submitted.Status, submitted.RejectionReason)
	}
	if submitted.AuthorityReference == "" {
		t.Fatal("expected authority reference")
	}
}

func TestInvoiceSequenceNumbersAreGapless(t *testing.T) {
	f := newInvoiceFixture(t)
	first := createFor(t, f, invoiceRequest("inv-1", invoicing.CreateLineInput{Description: "fees", Amount: dec("10.00")}))
	second := createFor(t, f, invoiceRequest("inv-2", invoicing.CreateLineInput{Description: "fees", Amount: dec("10.00")}))
	for index, invoice := range []invoicing.Invoice{first, second} {
		finalized, err := f.service.Finalize(context.Background(), invoice.ID)
		if err != nil {
			t.Fatalf("finalize: %v", err)
		}
		if finalized.SequenceNumber != int64(index+1) {
			t.Fatalf("sequence = %d, want %d", finalized.SequenceNumber, index+1)
		}
	}
}

func TestFinalizedInvoiceLinesAreImmutable(t *testing.T) {
	f := newInvoiceFixture(t)
	invoice := createFor(t, f, invoiceRequest("inv-1", invoicing.CreateLineInput{Description: "fees", Amount: dec("10.00")}))
	if _, err := f.service.Finalize(context.Background(), invoice.ID); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if _, err := f.db.DB().ExecContext(context.Background(), `UPDATE invoice_lines SET amount = 999 WHERE invoice_id = ?::uuid`, invoice.ID); err == nil {
		t.Fatal("expected finalized invoice line update to be rejected by trigger")
	}
}

func TestInvoiceRejectionByAuthority(t *testing.T) {
	f := newInvoiceFixture(t)
	invoice := createFor(t, f, invoiceRequest("inv-1", invoicing.CreateLineInput{Description: "REJECT invalid line", Amount: dec("10.00")}))
	if _, err := f.service.Finalize(context.Background(), invoice.ID); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	submitted, err := f.service.Submit(context.Background(), invoice.ID)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if submitted.Status != invoicing.StatusRejected {
		t.Fatalf("status = %s, want REJECTED", submitted.Status)
	}
	if submitted.RejectionReason == "" {
		t.Fatal("expected rejection reason")
	}
}

func TestCreditNoteCorrectsAcceptedInvoice(t *testing.T) {
	f := newInvoiceFixture(t)
	invoice := createFor(t, f, invoiceRequest("inv-1", invoicing.CreateLineInput{Description: "fees", Amount: dec("100.00"), TaxAmount: dec("16.00")}))
	if _, err := f.service.Finalize(context.Background(), invoice.ID); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if _, err := f.service.Submit(context.Background(), invoice.ID); err != nil {
		t.Fatalf("submit: %v", err)
	}
	note, err := f.service.IssueCreditNote(context.Background(), "cn-1", invoice.ID, dec("58.00"), "overcharged fees")
	if err != nil {
		t.Fatalf("credit note: %v", err)
	}
	if note.Status != "ACCEPTED" {
		t.Fatalf("credit note status = %s, want ACCEPTED", note.Status)
	}
	if note.AuthorityReference == "" {
		t.Fatal("expected credit note authority reference")
	}
	// replay returns the same note
	replay, err := f.service.IssueCreditNote(context.Background(), "cn-1", invoice.ID, dec("58.00"), "overcharged fees")
	if err != nil {
		t.Fatalf("credit note replay: %v", err)
	}
	if replay.ID != note.ID {
		t.Fatal("expected replay to return the original credit note")
	}
}

func TestCreditNoteRejectsExcessiveAmountAndDrafts(t *testing.T) {
	f := newInvoiceFixture(t)
	invoice := createFor(t, f, invoiceRequest("inv-1", invoicing.CreateLineInput{Description: "fees", Amount: dec("100.00")}))
	if _, err := f.service.IssueCreditNote(context.Background(), "cn-1", invoice.ID, dec("10.00"), "early"); !errors.Is(err, invoicing.ErrInvalidTransition) {
		t.Fatalf("err = %v, want invalid transition — drafts cannot be credit-noted", err)
	}
	if _, err := f.service.Finalize(context.Background(), invoice.ID); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if _, err := f.service.IssueCreditNote(context.Background(), "cn-2", invoice.ID, dec("500.00"), "too much"); !errors.Is(err, invoicing.ErrInvalidInvoice) {
		t.Fatalf("err = %v, want invalid invoice — credit exceeds total", err)
	}
}

func TestInvoiceCreationIsIdempotent(t *testing.T) {
	f := newInvoiceFixture(t)
	request := invoiceRequest("inv-1", invoicing.CreateLineInput{Description: "fees", Amount: dec("10.00")})
	first := createFor(t, f, request)
	second := createFor(t, f, request)
	if second.ID != first.ID {
		t.Fatal("expected replay to return original invoice")
	}
	conflicting := invoiceRequest("inv-1", invoicing.CreateLineInput{Description: "different", Amount: dec("20.00")})
	conflicting.MerchantID = f.merchantID
	if _, err := f.service.Create(context.Background(), conflicting); !errors.Is(err, invoicing.ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want conflict", err)
	}
}

func TestExemptLineCannotCarryTax(t *testing.T) {
	f := newInvoiceFixture(t)
	request := invoiceRequest("inv-1", invoicing.CreateLineInput{Description: "interchange", Amount: dec("18.00"), TaxAmount: dec("2.00"), Exempt: true})
	request.MerchantID = f.merchantID
	if _, err := f.service.Create(context.Background(), request); !errors.Is(err, invoicing.ErrInvalidInvoice) {
		t.Fatalf("err = %v, want invalid invoice", err)
	}
}
