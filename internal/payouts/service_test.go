package payouts_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/cardholder"
	"full_card/internal/database"
	"full_card/internal/ledger"
	"full_card/internal/payouts"
	"full_card/internal/testutil"
)

func dec(value string) decimal.Decimal {
	parsed, err := decimal.NewFromString(value)
	if err != nil {
		panic(err)
	}
	return parsed
}

type payoutFixture struct {
	db         database.Service
	service    *payouts.Service
	ledger     *ledger.SQLService
	simulator  *payouts.PesaLinkSimulator
	merchantID string
	source     ledger.Account
	clearing   ledger.Account
}

func newPayoutFixture(t *testing.T) payoutFixture {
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
	source := create(ledger.AccountClassLiability, ledger.NormalBalanceCredit)
	clearing := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit)
	bank := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit)

	// fund the merchant payable as if captures had happened, and prefund the
	// rail settlement account the way treasury would before payouts execute
	fundPostings := []ledger.Posting{
		{AccountID: bank.ID, AssetCode: "KES", Direction: ledger.PostingDirectionDebit, Amount: dec("1000.00"), Sequence: 1},
		{AccountID: source.ID, AssetCode: "KES", Direction: ledger.PostingDirectionCredit, Amount: dec("1000.00"), Sequence: 2},
		{AccountID: clearing.ID, AssetCode: "KES", Direction: ledger.PostingDirectionDebit, Amount: dec("1000.00"), Sequence: 3},
		{AccountID: bank.ID, AssetCode: "KES", Direction: ledger.PostingDirectionCredit, Amount: dec("1000.00"), Sequence: 4},
	}
	if _, err := ledgerService.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "fund-merchant", Type: "FUNDING", Status: ledger.JournalStatusPosted, OccurredAt: time.Now().UTC(),
	}, fundPostings); err != nil {
		t.Fatalf("fund merchant payable: %v", err)
	}

	parties := cardholder.NewSQLStore(db.DB())
	party, err := parties.CreateParty(ctx, cardholder.CreatePartyInput{Type: cardholder.PartyTypeMerchant, LegalName: "Mart", Country: "KE", Resident: true})
	if err != nil {
		t.Fatalf("create party: %v", err)
	}
	// merchants table requires a row for the payout FK; insert directly
	if _, err := db.DB().ExecContext(ctx, `
		INSERT INTO merchants (party_id, code, mcc, country, settlement_account_id, reserve_rate, status)
		VALUES (?::uuid, 'mart', '5411', 'KE', ?::uuid, 0, 'ACTIVE')`, party.ID, source.ID); err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	var merchantID string
	if err := db.DB().QueryRowContext(ctx, `SELECT id::text FROM merchants WHERE code = 'mart'`).Scan(&merchantID); err != nil {
		t.Fatalf("load merchant: %v", err)
	}

	simulator := payouts.NewPesaLinkSimulator()
	rail := payouts.NewPesaLinkRail(simulator, "settlement-account-1")
	service := payouts.NewService(db.DB(), ledgerService, nil, map[string]payouts.Rail{"PESALINK": rail}, map[string]string{"PESALINK": clearing.ID})
	return payoutFixture{
		db: db, service: service, ledger: ledgerService, simulator: simulator,
		merchantID: merchantID, source: source, clearing: clearing,
	}
}

func payoutRequest(key, amount, accountNumber string) payouts.CreateRequest {
	return payouts.CreateRequest{
		IdempotencyKey: key,
		Rail:           "PESALINK",
		Amount:         dec(amount),
		AssetCode:      "KES",
		Destination:    map[string]any{"bank_code": "01", "account_number": accountNumber, "account_name": "Mart", "narrative": "settlement"},
	}
}

func createFor(t *testing.T, f payoutFixture, request payouts.CreateRequest) payouts.Payout {
	t.Helper()
	request.MerchantID = f.merchantID
	request.SourceAccountID = f.source.ID
	payout, err := f.service.Create(context.Background(), request)
	if err != nil {
		t.Fatalf("create payout: %v", err)
	}
	return payout
}

func TestPayoutSettlesAndCapturesReservedFunds(t *testing.T) {
	f := newPayoutFixture(t)
	payout := createFor(t, f, payoutRequest("pay-1", "400.00", "KE01001001"))
	if payout.Status != payouts.StatusSubmitted {
		t.Fatalf("status = %s, want SUBMITTED", payout.Status)
	}
	// funds are held: available balance drops while posted balance is unchanged
	available, err := f.ledger.AvailableBalance(context.Background(), f.source.ID)
	if err != nil {
		t.Fatalf("available: %v", err)
	}
	if !available.Equal(dec("600.00")) {
		t.Fatalf("available = %s, want 600 after hold", available)
	}
	settled, err := f.service.Refresh(context.Background(), payout.ID)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if settled.Status != payouts.StatusClosed {
		t.Fatalf("status = %s, want CLOSED after settlement", settled.Status)
	}
	balance, err := f.ledger.Balance(context.Background(), f.source.ID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if !balance.Equal(dec("600.00")) {
		t.Fatalf("merchant payable = %s, want 600 after payout capture", balance)
	}
	clearingBalance, err := f.ledger.Balance(context.Background(), f.clearing.ID)
	if err != nil {
		t.Fatalf("clearing balance: %v", err)
	}
	if !clearingBalance.Equal(dec("600.00")) {
		t.Fatalf("cash at rail = %s, want 600 — payout consumes prefunded rail cash", clearingBalance)
	}
}

func TestPayoutReplayDoesNotDuplicateSubmission(t *testing.T) {
	f := newPayoutFixture(t)
	request := payoutRequest("pay-1", "400.00", "KE01001001")
	first := createFor(t, f, request)
	second := createFor(t, f, request)
	if second.ID != first.ID {
		t.Fatal("expected replay to return the original payout")
	}
}

func TestPayoutRejectsConflictingKeyReuse(t *testing.T) {
	f := newPayoutFixture(t)
	createFor(t, f, payoutRequest("pay-1", "400.00", "KE01001001"))
	conflicting := payoutRequest("pay-1", "500.00", "KE01001001")
	conflicting.MerchantID = f.merchantID
	conflicting.SourceAccountID = f.source.ID
	if _, err := f.service.Create(context.Background(), conflicting); !errors.Is(err, payouts.ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want idempotency conflict", err)
	}
}

func TestPayoutRejectionReleasesReservedFunds(t *testing.T) {
	f := newPayoutFixture(t)
	payout := createFor(t, f, payoutRequest("pay-1", "400.00", "REJECT-account"))
	if payout.Status != payouts.StatusClosed {
		t.Fatalf("status = %s, want CLOSED after rejection resolution", payout.Status)
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.source.ID)
	if err != nil {
		t.Fatalf("available: %v", err)
	}
	if !available.Equal(dec("1000.00")) {
		t.Fatalf("available = %s, want 1000 — hold must be released on rejection", available)
	}
	stored, err := f.service.Get(context.Background(), payout.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.FailureReason == "" {
		t.Fatal("expected failure reason to be recorded")
	}
}

func TestPayoutPendingStaysOpenUntilSettled(t *testing.T) {
	f := newPayoutFixture(t)
	payout := createFor(t, f, payoutRequest("pay-1", "400.00", "PENDING-account"))
	pending, err := f.service.Refresh(context.Background(), payout.ID)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if pending.Status == payouts.StatusClosed {
		t.Fatal("pending payout must not close")
	}
}

func TestPayoutRejectsInsufficientFunds(t *testing.T) {
	f := newPayoutFixture(t)
	request := payoutRequest("pay-1", "2000.00", "KE01001001")
	request.MerchantID = f.merchantID
	request.SourceAccountID = f.source.ID
	if _, err := f.service.Create(context.Background(), request); err == nil {
		t.Fatal("expected insufficient funds rejection")
	}
}

func TestPayoutStateMachineRejectsInvalidTransitions(t *testing.T) {
	if err := payouts.ValidateTransition(payouts.StatusCreated, payouts.StatusSettled); !errors.Is(err, payouts.ErrInvalidTransition) {
		t.Fatalf("err = %v, want invalid transition", err)
	}
	if err := payouts.ValidateTransition(payouts.StatusCreated, payouts.StatusComplianceChecked); err != nil {
		t.Fatalf("valid transition rejected: %v", err)
	}
	if err := payouts.ValidateTransition(payouts.StatusFailed, payouts.StatusRefundQueued); err != nil {
		t.Fatalf("refund queue transition rejected: %v", err)
	}
}
