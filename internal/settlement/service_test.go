package settlement_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/acquiring"
	"full_card/internal/cardholder"
	"full_card/internal/database"
	"full_card/internal/ledger"
	"full_card/internal/payouts"
	"full_card/internal/settlement"
	"full_card/internal/testutil"
)

func dec(value string) decimal.Decimal {
	parsed, err := decimal.NewFromString(value)
	if err != nil {
		panic(err)
	}
	return parsed
}

type settlementFixture struct {
	service      *settlement.Service
	acquiring    *acquiring.Service
	payouts      *payouts.Service
	ledger       *ledger.SQLService
	merchant     acquiring.Merchant
	receivable   ledger.Account
	railClearing ledger.Account
	bank         ledger.Account
}

func adaptMerchant(m acquiring.Merchant, assetCode string) settlement.Merchant {
	return settlement.Merchant{
		ID:                  m.ID,
		SettlementAccountID: m.SettlementAccountID,
		ReserveAccountID:    m.ReserveAccountID,
		AssetCode:           assetCode,
	}
}

func newSettlementFixture(t *testing.T) settlementFixture {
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
	reserveAccount := create(ledger.AccountClassLiability, ledger.NormalBalanceCredit)
	receivable := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit)
	revenue := create(ledger.AccountClassRevenue, ledger.NormalBalanceCredit)
	taxLiab := create(ledger.AccountClassLiability, ledger.NormalBalanceCredit)
	railClearing := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit)
	equity := create(ledger.AccountClassEquity, ledger.NormalBalanceCredit)

	// treasury prefunds the rail settlement account from operating capital
	prefund := []ledger.Posting{
		{AccountID: railClearing.ID, AssetCode: "KES", Direction: ledger.PostingDirectionDebit, Amount: dec("10000.00"), Sequence: 1},
		{AccountID: equity.ID, AssetCode: "KES", Direction: ledger.PostingDirectionCredit, Amount: dec("10000.00"), Sequence: 2},
	}
	if _, err := ledgerService.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "prefund", Type: "PREFUND", Status: ledger.JournalStatusPosted, OccurredAt: time.Now().UTC(),
	}, prefund); err != nil {
		t.Fatalf("prefund: %v", err)
	}
	parties := cardholder.NewSQLStore(db.DB())
	party, err := parties.CreateParty(ctx, cardholder.CreatePartyInput{Type: cardholder.PartyTypeMerchant, LegalName: "Mart", Country: "KE", Resident: true})
	if err != nil {
		t.Fatalf("create party: %v", err)
	}
	merchantStore := acquiring.NewSQLStore(db.DB())
	merchant, err := merchantStore.CreateMerchant(ctx, acquiring.CreateMerchantInput{
		PartyID: party.ID, Code: "mart", MCC: "5411", Country: "KE",
		SettlementAccountID: settleAccount.ID, ReserveAccountID: reserveAccount.ID, ReserveRate: dec("0.10"),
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
	merchant, _ = merchantStore.GetMerchant(ctx, merchant.ID)

	acquiringService := acquiring.NewService(db.DB(), merchantStore, ledgerService, acquiring.StaticAuthorizer{}, nil, nil, acquiring.AcquirerAccounts{
		SchemeReceivableAccountID: receivable.ID, RevenueAccountID: revenue.ID, TaxLiabilityAccountID: taxLiab.ID,
	})
	simulator := payouts.NewPesaLinkSimulator()
	rail := payouts.NewPesaLinkRail(simulator, "settlement-account-1")
	payoutService := payouts.NewService(db.DB(), ledgerService, nil, map[string]payouts.Rail{"PESALINK": rail}, map[string]string{"PESALINK": railClearing.ID})
	resolver := settlement.MerchantResolver(func(ctx context.Context, id string) (settlement.Merchant, error) {
		m, err := merchantStore.GetMerchant(ctx, id)
		if err != nil {
			return settlement.Merchant{}, err
		}
		return adaptMerchant(m, "KES"), nil
	})
	service := settlement.NewService(db.DB(), ledgerService, resolver, payoutService)
	return settlementFixture{
		service: service, acquiring: acquiringService, payouts: payoutService, ledger: ledgerService,
		merchant: merchant, receivable: receivable, railClearing: railClearing,
	}
}

func captureVolume(t *testing.T, f settlementFixture, key, amount string) {
	t.Helper()
	txn, err := f.acquiring.Authorize(context.Background(), acquiring.AuthorizeRequest{
		IdempotencyKey: "auth-" + key, MerchantID: f.merchant.ID, Amount: dec(amount), Currency: "KES", CardTokenRef: "tok",
	})
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if _, err := f.acquiring.Capture(context.Background(), acquiring.CaptureRequest{
		IdempotencyKey: "cap-" + key, TransactionID: txn.ID, Amount: dec(amount),
	}); err != nil {
		t.Fatalf("capture: %v", err)
	}
}

func TestSettlementBatchCalculatesNetObligationAndCreatesPayout(t *testing.T) {
	f := newSettlementFixture(t)
	captureVolume(t, f, "1", "1000.00")
	batch, err := f.service.Generate(context.Background(), settlement.GenerateRequest{
		IdempotencyKey: "settle-1", MerchantID: f.merchant.ID, CutoffAt: time.Now().UTC(),
		Rail: "PESALINK", Destination: map[string]any{"bank_code": "01", "account_number": "KE01001001"},
	})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	// capture 1000: mdr 39 + gateway 5, reserve (956)*0.1 = 95.6, net payable 860.4
	if !batch.PayoutAmount.Equal(dec("860.4")) {
		t.Fatalf("payout amount = %s, want 860.4", batch.PayoutAmount)
	}
	if batch.Status != settlement.BatchPayoutCreated {
		t.Fatalf("status = %s, want PAYOUT_CREATED", batch.Status)
	}
	if batch.PayoutID == "" {
		t.Fatal("expected payout instruction to be created")
	}
	if !batch.ReserveBalance.Equal(dec("95.6")) {
		t.Fatalf("reserve balance = %s, want 95.6", batch.ReserveBalance)
	}
	// settle the payout through the rail, then refresh the batch
	if _, err := f.payouts.Refresh(context.Background(), batch.PayoutID); err != nil {
		t.Fatalf("refresh payout: %v", err)
	}
	refreshed, err := f.service.Refresh(context.Background(), batch.ID)
	if err != nil {
		t.Fatalf("refresh batch: %v", err)
	}
	if refreshed.Status != settlement.BatchSettled {
		t.Fatalf("batch status = %s, want SETTLED", refreshed.Status)
	}
	balance, err := f.ledger.Balance(context.Background(), f.merchant.SettlementAccountID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if !balance.IsZero() {
		t.Fatalf("merchant payable = %s after settlement, want 0", balance)
	}
}

func TestSettlementIsIdempotentAndRejectsConflict(t *testing.T) {
	f := newSettlementFixture(t)
	captureVolume(t, f, "1", "1000.00")
	request := settlement.GenerateRequest{
		IdempotencyKey: "settle-1", MerchantID: f.merchant.ID, CutoffAt: time.Now().UTC().Truncate(time.Second),
		Rail: "PESALINK", Destination: map[string]any{"bank_code": "01", "account_number": "KE01001001"},
	}
	first, err := f.service.Generate(context.Background(), request)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	second, err := f.service.Generate(context.Background(), request)
	if err != nil {
		t.Fatalf("replay generate: %v", err)
	}
	if second.ID != first.ID {
		t.Fatal("expected replay to return original batch")
	}
	conflicting := request
	conflicting.CutoffAt = request.CutoffAt.Add(time.Hour)
	if _, err := f.service.Generate(context.Background(), conflicting); !errors.Is(err, settlement.ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want conflict", err)
	}
}

func TestSettlementSecondCycleOnlyPaysNewVolume(t *testing.T) {
	f := newSettlementFixture(t)
	captureVolume(t, f, "1", "1000.00")
	first, err := f.service.Generate(context.Background(), settlement.GenerateRequest{
		IdempotencyKey: "settle-1", MerchantID: f.merchant.ID, CutoffAt: time.Now().UTC(),
		Rail: "PESALINK", Destination: map[string]any{"bank_code": "01", "account_number": "KE01001001"},
	})
	if err != nil {
		t.Fatalf("generate first: %v", err)
	}
	if _, err := f.payouts.Refresh(context.Background(), first.PayoutID); err != nil {
		t.Fatalf("refresh payout: %v", err)
	}
	captureVolume(t, f, "2", "500.00")
	second, err := f.service.Generate(context.Background(), settlement.GenerateRequest{
		IdempotencyKey: "settle-2", MerchantID: f.merchant.ID, CutoffAt: time.Now().UTC(),
		Rail: "PESALINK", Destination: map[string]any{"bank_code": "01", "account_number": "KE01001001"},
	})
	if err != nil {
		t.Fatalf("generate second: %v", err)
	}
	// 500 capture: mdr 24.5, gateway 5, reserve (470.5)*0.1=47.05 → net 423.45
	if !second.PayoutAmount.Equal(dec("423.45")) {
		t.Fatalf("second payout = %s, want 423.45 — only new volume may be settled", second.PayoutAmount)
	}
}

func TestSettlementReserveReleaseAddsToPayout(t *testing.T) {
	f := newSettlementFixture(t)
	captureVolume(t, f, "1", "1000.00")
	batch, err := f.service.Generate(context.Background(), settlement.GenerateRequest{
		IdempotencyKey: "settle-1", MerchantID: f.merchant.ID, CutoffAt: time.Now().UTC(),
		ReserveReleaseAmount: dec("50.00"),
		Rail:                 "PESALINK", Destination: map[string]any{"bank_code": "01", "account_number": "KE01001001"},
	})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if !batch.PayoutAmount.Equal(dec("910.4")) {
		t.Fatalf("payout = %s, want 860.4+50 = 910.4", batch.PayoutAmount)
	}
	reserveBalance, err := f.ledger.Balance(context.Background(), f.merchant.ReserveAccountID)
	if err != nil {
		t.Fatalf("reserve balance: %v", err)
	}
	if !reserveBalance.Equal(dec("45.6")) {
		t.Fatalf("reserve = %s, want 95.6-50 = 45.6", reserveBalance)
	}
}

func TestSettlementPositionProjectsExposure(t *testing.T) {
	f := newSettlementFixture(t)
	captureVolume(t, f, "1", "1000.00")
	position, err := f.service.Position(context.Background(), f.merchant.ID)
	if err != nil {
		t.Fatalf("position: %v", err)
	}
	if !position.PayableBalance.Equal(dec("860.4")) {
		t.Fatalf("payable = %s, want 860.4", position.PayableBalance)
	}
	if !position.ReserveBalance.Equal(dec("95.6")) {
		t.Fatalf("reserve = %s, want 95.6", position.ReserveBalance)
	}
	if !position.HeldForPayouts.IsZero() {
		t.Fatalf("held = %s, want 0 before payout creation", position.HeldForPayouts)
	}
}
