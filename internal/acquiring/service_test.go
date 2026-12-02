package acquiring_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"full_card/internal/acquiring"
	"full_card/internal/ledger"
	"full_card/internal/tax"
)

type scriptedAuthorizer struct {
	outcome acquiring.AuthorizationOutcome
	calls   int
}

func (s *scriptedAuthorizer) Authorize(_ context.Context, _ acquiring.AuthorizeRequest) (acquiring.AuthorizationOutcome, error) {
	s.calls++
	return s.outcome, nil
}

type serviceFixture struct {
	merchantFixture
	service     *acquiring.Service
	authorizer  *scriptedAuthorizer
	ledger      *ledger.SQLService
	receivable  ledger.Account
	interchange ledger.Account
	schemeExp   ledger.Account
	revenue     ledger.Account
	taxLiab     ledger.Account
	merchant    acquiring.Merchant
}

func newServiceFixture(t *testing.T, outcome acquiring.AuthorizationOutcome) serviceFixture {
	t.Helper()
	base := newMerchantFixture(t)
	ctx := context.Background()
	ledgerService := ledger.NewSQLService(base.db.DB())
	create := func(class ledger.AccountClass, normal ledger.NormalBalance) ledger.Account {
		account, err := ledgerService.CreateAccount(ctx, ledger.Account{Class: class, NormalBalance: normal, AssetCode: "KES"})
		if err != nil {
			t.Fatalf("create account: %v", err)
		}
		return account
	}
	receivable := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit)
	revenue := create(ledger.AccountClassRevenue, ledger.NormalBalanceCredit)
	taxLiab := create(ledger.AccountClassLiability, ledger.NormalBalanceCredit)

	store := base.store
	merchant, err := store.CreateMerchant(ctx, validMerchantInput(base))
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	if _, err := store.UpdateMerchantStatus(ctx, merchant.ID, acquiring.MerchantStatusActive); err != nil {
		t.Fatalf("activate merchant: %v", err)
	}
	if _, err := store.CreateFeeSchedule(ctx, merchant.ID, feeScheduleInput(1, time.Now().UTC().Add(-time.Hour))); err != nil {
		t.Fatalf("create fee schedule: %v", err)
	}

	engine, err := tax.NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("load tax engine: %v", err)
	}
	packages, err := tax.LoadRulePackages("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("load tax packages: %v", err)
	}
	if err := tax.NewSQLStore(base.db.DB()).RegisterPackages(ctx, packages); err != nil {
		t.Fatalf("register tax packages: %v", err)
	}
	fake := &scriptedAuthorizer{outcome: outcome}
	service := acquiring.NewService(base.db.DB(), store, ledgerService, fake, engine, tax.NewSQLStore(base.db.DB()), acquiring.AcquirerAccounts{
		SchemeReceivableAccountID: receivable.ID,
		RevenueAccountID:          revenue.ID,
		TaxLiabilityAccountID:     taxLiab.ID,
	})
	return serviceFixture{
		merchantFixture: base,
		service:         service,
		authorizer:      fake,
		ledger:          ledgerService,
		receivable:      receivable,
		revenue:         revenue,
		taxLiab:         taxLiab,
		merchant:        merchant,
	}
}

func approvedOutcome() acquiring.AuthorizationOutcome {
	return acquiring.AuthorizationOutcome{Approved: true, ResponseCode: "00", ApprovalCode: "A12345", STAN: "000001", RRN: "RRN0001"}
}

func authorizeRequest(key string, amount string) acquiring.AuthorizeRequest {
	return acquiring.AuthorizeRequest{
		IdempotencyKey: key,
		Amount:         dec(amount),
		Currency:       "KES",
		CardTokenRef:   "tok_1",
		OccurredAt:     time.Now().UTC(),
	}
}

func authorizeFor(t *testing.T, f serviceFixture, key, amount string) acquiring.Transaction {
	t.Helper()
	request := authorizeRequest(key, amount)
	request.MerchantID = f.merchant.ID
	txn, err := f.service.Authorize(context.Background(), request)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	return txn
}

func TestAuthorizeApprovedPersistsAndReplaysWithoutReauthorizingUpstream(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	request := authorizeRequest("auth-1", "1000.00")
	request.MerchantID = f.merchant.ID
	txn, err := f.service.Authorize(context.Background(), request)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if txn.Status != acquiring.TransactionStatusAuthorized {
		t.Fatalf("status = %s, want AUTHORIZED", txn.Status)
	}
	replay, err := f.service.Authorize(context.Background(), request)
	if err != nil {
		t.Fatalf("authorize replay: %v", err)
	}
	if replay.ID != txn.ID {
		t.Fatal("expected replay to return the original transaction")
	}
	if f.authorizer.calls != 1 {
		t.Fatalf("upstream authorizer calls = %d, want 1", f.authorizer.calls)
	}
}

func TestAuthorizeRejectsConflictingKeyReuse(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	authorizeFor(t, f, "auth-1", "1000.00")
	request := authorizeRequest("auth-1", "500.00")
	request.MerchantID = f.merchant.ID
	if _, err := f.service.Authorize(context.Background(), request); !errors.Is(err, acquiring.ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want idempotency conflict", err)
	}
}

func TestAuthorizeDeclinedIsPersisted(t *testing.T) {
	f := newServiceFixture(t, acquiring.AuthorizationOutcome{Approved: false, ResponseCode: "05"})
	txn := authorizeFor(t, f, "auth-d", "1000.00")
	if txn.Status != acquiring.TransactionStatusDeclined {
		t.Fatalf("status = %s, want DECLINED", txn.Status)
	}
	capture := acquiring.CaptureRequest{IdempotencyKey: "cap-d", TransactionID: txn.ID, Amount: dec("1000.00")}
	if _, err := f.service.Capture(context.Background(), capture); !errors.Is(err, acquiring.ErrInvalidCapture) {
		t.Fatalf("capture err = %v, want invalid capture", err)
	}
}

func TestCaptureFullPostsWaterfallAndAccruesFeeTaxes(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := authorizeFor(t, f, "auth-1", "1000.00")
	captured, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{
		IdempotencyKey: "cap-1", TransactionID: txn.ID, Amount: dec("1000.00"), OccurredAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if captured.Status != acquiring.TransactionStatusCaptured {
		t.Fatalf("status = %s, want CAPTURED", captured.Status)
	}
	if !captured.CapturedAmount.Equal(dec("1000.00")) {
		t.Fatalf("captured amount = %s", captured.CapturedAmount)
	}
	ctx := context.Background()
	balance := func(id string) string {
		b, err := f.ledger.Balance(ctx, id)
		if err != nil {
			t.Fatalf("balance: %v", err)
		}
		return b.String()
	}
	// mdr = 1000*0.029 + 10 = 39; interchange = 1000*0.018 = 18; scheme = 1000*0.002 = 2
	// markup = 39 - 18 - 2 = 19; gateway = 5; net before reserve = 1000 - 39 - 5 = 956
	// reserve = 95.60; net payable = 860.40; scheme settlement = 1000 - 18 - 2 = 980
	if got := balance(f.receivable.ID); got != "980" {
		t.Errorf("scheme receivable = %s, want 980", got)
	}
	if got := balance(f.settlement.ID); got != "860.4" {
		t.Errorf("merchant payable = %s, want 860.4", got)
	}
	if got := balance(f.reserve.ID); got != "95.6" {
		t.Errorf("reserve = %s, want 95.6", got)
	}
	// revenue 19 + 5 = 24 gross; the VAT accrual only moves collected tax to the
	// liability account, so revenue plus liability must still total 24.
	revenueBalance := balance(f.revenue.ID)
	vatBalance := balance(f.taxLiab.ID)
	combined := dec(revenueBalance).Add(dec(vatBalance))
	if !combined.Equal(dec("24")) {
		t.Errorf("revenue %s + vat %s = %s, want 24 total", revenueBalance, vatBalance, combined)
	}
}

func TestCaptureReplayDoesNotMoveMoneyTwice(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := authorizeFor(t, f, "auth-1", "1000.00")
	capture := acquiring.CaptureRequest{IdempotencyKey: "cap-1", TransactionID: txn.ID, Amount: dec("1000.00"), OccurredAt: time.Now().UTC()}
	if _, err := f.service.Capture(context.Background(), capture); err != nil {
		t.Fatalf("capture: %v", err)
	}
	replay, err := f.service.Capture(context.Background(), capture)
	if err != nil {
		t.Fatalf("capture replay: %v", err)
	}
	if replay.Status != acquiring.TransactionStatusCaptured {
		t.Fatalf("replay status = %s, want CAPTURED", replay.Status)
	}
	balance, err := f.ledger.Balance(context.Background(), f.receivable.ID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if !balance.Equal(dec("980")) {
		t.Fatalf("scheme receivable = %s after replay, want 980 (no double movement)", balance)
	}
}

func TestCapturePartialThenCompleteTransitions(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := authorizeFor(t, f, "auth-1", "1000.00")
	first, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{IdempotencyKey: "cap-1", TransactionID: txn.ID, Amount: dec("400.00")})
	if err != nil {
		t.Fatalf("first capture: %v", err)
	}
	if first.Status != acquiring.TransactionStatusPartiallyCaptured {
		t.Fatalf("status = %s, want PARTIALLY_CAPTURED", first.Status)
	}
	second, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{IdempotencyKey: "cap-2", TransactionID: txn.ID, Amount: dec("600.00")})
	if err != nil {
		t.Fatalf("second capture: %v", err)
	}
	if second.Status != acquiring.TransactionStatusCaptured {
		t.Fatalf("status = %s, want CAPTURED", second.Status)
	}
	if _, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{IdempotencyKey: "cap-3", TransactionID: txn.ID, Amount: dec("1.00")}); !errors.Is(err, acquiring.ErrInvalidCapture) {
		t.Fatalf("overcapture err = %v, want invalid capture", err)
	}
}

func TestCaptureRejectsAmountExceedingAuthorization(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := authorizeFor(t, f, "auth-1", "1000.00")
	if _, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{IdempotencyKey: "cap-1", TransactionID: txn.ID, Amount: dec("1000.01")}); !errors.Is(err, acquiring.ErrInvalidCapture) {
		t.Fatalf("err = %v, want invalid capture", err)
	}
}

func TestReverseVoidsUncapturedAuthorization(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := authorizeFor(t, f, "auth-1", "1000.00")
	reversed, err := f.service.Reverse(context.Background(), "rev-1", txn.ID)
	if err != nil {
		t.Fatalf("reverse: %v", err)
	}
	if reversed.Status != acquiring.TransactionStatusReversed {
		t.Fatalf("status = %s, want REVERSED", reversed.Status)
	}
	again, err := f.service.Reverse(context.Background(), "rev-2", txn.ID)
	if err != nil {
		t.Fatalf("second reverse should be idempotent: %v", err)
	}
	if again.Status != acquiring.TransactionStatusReversed {
		t.Fatalf("status = %s after repeat, want REVERSED", again.Status)
	}
}

func TestReverseRejectsCapturedTransaction(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := authorizeFor(t, f, "auth-1", "1000.00")
	if _, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{IdempotencyKey: "cap-1", TransactionID: txn.ID, Amount: dec("500.00")}); err != nil {
		t.Fatalf("capture: %v", err)
	}
	if _, err := f.service.Reverse(context.Background(), "rev-1", txn.ID); !errors.Is(err, acquiring.ErrInvalidReversal) {
		t.Fatalf("err = %v, want invalid reversal — captured money must be refunded", err)
	}
}

func TestRefundPartialThenFullMovesMoneyBack(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := authorizeFor(t, f, "auth-1", "1000.00")
	if _, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{IdempotencyKey: "cap-1", TransactionID: txn.ID, Amount: dec("1000.00")}); err != nil {
		t.Fatalf("capture: %v", err)
	}
	refunded, err := f.service.Refund(context.Background(), acquiring.RefundRequest{IdempotencyKey: "ref-1", TransactionID: txn.ID, Amount: dec("400.00")})
	if err != nil {
		t.Fatalf("partial refund: %v", err)
	}
	if refunded.Status != acquiring.TransactionStatusPartiallyRefunded {
		t.Fatalf("status = %s, want PARTIALLY_REFUNDED", refunded.Status)
	}
	ctx := context.Background()
	payable, err := f.ledger.Balance(ctx, f.settlement.ID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if !payable.Equal(dec("460.4")) {
		t.Fatalf("merchant payable = %s after 400 refund, want 860.4-400=460.4", payable)
	}
	full, err := f.service.Refund(context.Background(), acquiring.RefundRequest{IdempotencyKey: "ref-2", TransactionID: txn.ID, Amount: dec("600.00")})
	if err != nil {
		t.Fatalf("completing refund: %v", err)
	}
	if full.Status != acquiring.TransactionStatusRefunded {
		t.Fatalf("status = %s, want REFUNDED", full.Status)
	}
	if _, err := f.service.Refund(context.Background(), acquiring.RefundRequest{IdempotencyKey: "ref-3", TransactionID: txn.ID, Amount: dec("1.00")}); !errors.Is(err, acquiring.ErrInvalidRefund) {
		t.Fatalf("overrefund err = %v, want invalid refund", err)
	}
}

func TestRefundReplayDoesNotMoveMoneyTwice(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := authorizeFor(t, f, "auth-1", "1000.00")
	if _, err := f.service.Capture(context.Background(), acquiring.CaptureRequest{IdempotencyKey: "cap-1", TransactionID: txn.ID, Amount: dec("1000.00")}); err != nil {
		t.Fatalf("capture: %v", err)
	}
	refund := acquiring.RefundRequest{IdempotencyKey: "ref-1", TransactionID: txn.ID, Amount: dec("400.00")}
	if _, err := f.service.Refund(context.Background(), refund); err != nil {
		t.Fatalf("refund: %v", err)
	}
	if _, err := f.service.Refund(context.Background(), refund); err != nil {
		t.Fatalf("refund replay: %v", err)
	}
	payable, err := f.ledger.Balance(context.Background(), f.settlement.ID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if !payable.Equal(dec("460.4")) {
		t.Fatalf("merchant payable = %s after replay, want 460.4 (no double movement)", payable)
	}
}

func TestRefundRejectsUncapturedAuthorization(t *testing.T) {
	f := newServiceFixture(t, approvedOutcome())
	txn := authorizeFor(t, f, "auth-1", "1000.00")
	if _, err := f.service.Refund(context.Background(), acquiring.RefundRequest{IdempotencyKey: "ref-1", TransactionID: txn.ID, Amount: dec("100.00")}); !errors.Is(err, acquiring.ErrInvalidRefund) {
		t.Fatalf("err = %v, want invalid refund", err)
	}
}
