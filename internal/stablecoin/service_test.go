package stablecoin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/database"
	"full_card/internal/ledger"
	"full_card/internal/stablecoin"
	"full_card/internal/testutil"
)

func dec(value string) decimal.Decimal {
	parsed, err := decimal.NewFromString(value)
	if err != nil {
		panic(err)
	}
	return parsed
}

type treasuryFixture struct {
	service     *stablecoin.Service
	simulator   *stablecoin.Simulator
	ledger      *ledger.SQLService
	treasury    ledger.Account
	chainSettle ledger.Account
}

func newTreasuryFixture(t *testing.T, requiredConfirmations int) treasuryFixture {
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
	if _, err := ledgerService.CreateAsset(ctx, ledger.Asset{Code: "USDC", Type: ledger.AssetTypeCrypto, Scale: 6}); err != nil {
		t.Fatalf("create asset: %v", err)
	}
	create := func(class ledger.AccountClass, normal ledger.NormalBalance) ledger.Account {
		account, err := ledgerService.CreateAccount(ctx, ledger.Account{Class: class, NormalBalance: normal, AssetCode: "USDC"})
		if err != nil {
			t.Fatalf("create account: %v", err)
		}
		return account
	}
	treasury := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit)
	chainSettle := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit)
	capital := create(ledger.AccountClassEquity, ledger.NormalBalanceCredit)
	if _, err := ledgerService.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "fund-treasury", Type: "FUNDING", Status: ledger.JournalStatusPosted, OccurredAt: time.Now().UTC(),
	}, []ledger.Posting{
		{AccountID: treasury.ID, AssetCode: "USDC", Direction: ledger.PostingDirectionDebit, Amount: dec("10000.00"), Sequence: 1},
		{AccountID: capital.ID, AssetCode: "USDC", Direction: ledger.PostingDirectionCredit, Amount: dec("10000.00"), Sequence: 2},
	}); err != nil {
		t.Fatalf("fund: %v", err)
	}
	simulator := stablecoin.NewSimulator()
	service := stablecoin.NewService(db.DB(), ledgerService, simulator, map[string]string{"USDC": chainSettle.ID}, requiredConfirmations)
	return treasuryFixture{service: service, simulator: simulator, ledger: ledgerService, treasury: treasury, chainSettle: chainSettle}
}

func outboundRequest(key, amount, destination string) stablecoin.InitiateRequest {
	return stablecoin.InitiateRequest{
		IdempotencyKey:     key,
		Direction:          stablecoin.DirectionOutbound,
		AssetCode:          "USDC",
		Chain:              "ethereum",
		Network:            "sepolia",
		Amount:             dec(amount),
		SourceAddress:      "0xtreasury",
		DestinationAddress: destination,
	}
}

func initiateFor(t *testing.T, f treasuryFixture, request stablecoin.InitiateRequest) stablecoin.Transfer {
	t.Helper()
	request.LedgerAccountID = f.treasury.ID
	transfer, err := f.service.Initiate(context.Background(), request)
	if err != nil {
		t.Fatalf("initiate: %v", err)
	}
	return transfer
}

func TestOutboundTransferConfirmsAfterFinalityThreshold(t *testing.T) {
	f := newTreasuryFixture(t, 3)
	transfer := initiateFor(t, f, outboundRequest("trf-1", "500.00", "0xmerchant"))
	if transfer.Status != stablecoin.StatusSubmitted {
		t.Fatalf("status = %s, want SUBMITTED", transfer.Status)
	}
	// funds held but not yet moved
	available, err := f.ledger.AvailableBalance(context.Background(), f.treasury.ID)
	if err != nil {
		t.Fatalf("available: %v", err)
	}
	if !available.Equal(dec("9500.00")) {
		t.Fatalf("available = %s, want 9500 during hold", available)
	}
	// first poll: chain hash appears, CONFIRMING
	refreshed, err := f.service.Refresh(context.Background(), transfer.ID)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if refreshed.ChainTransactionHash == "" {
		t.Fatal("expected chain transaction hash after first poll")
	}
	// polls until finality
	for i := 0; i < 2; i++ {
		refreshed, err = f.service.Refresh(context.Background(), transfer.ID)
		if err != nil {
			t.Fatalf("refresh: %v", err)
		}
	}
	if refreshed.Status != stablecoin.StatusConfirmed {
		t.Fatalf("status = %s, want CONFIRMED after 3 confirmations (have %d)", refreshed.Status, refreshed.Confirmations)
	}
	balance, err := f.ledger.Balance(context.Background(), f.treasury.ID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if !balance.Equal(dec("9500.00")) {
		t.Fatalf("treasury = %s, want 9500 after capture", balance)
	}
	chainBalance, err := f.ledger.Balance(context.Background(), f.chainSettle.ID)
	if err != nil {
		t.Fatalf("chain balance: %v", err)
	}
	if !chainBalance.Equal(dec("500.00")) {
		t.Fatalf("chain settlement = %s, want 500", chainBalance)
	}
}

func TestSanctionedAddressIsRejectedBeforeFundsMove(t *testing.T) {
	f := newTreasuryFixture(t, 1)
	request := outboundRequest("trf-1", "500.00", "0xSANCTIONED-address")
	request.LedgerAccountID = f.treasury.ID
	if _, err := f.service.Initiate(context.Background(), request); !errors.Is(err, stablecoin.ErrScreeningFailed) {
		t.Fatalf("err = %v, want screening failed", err)
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.treasury.ID)
	if err != nil {
		t.Fatalf("available: %v", err)
	}
	if !available.Equal(dec("10000.00")) {
		t.Fatalf("available = %s, want 10000 — no hold for screened-out address", available)
	}
}

func TestFailedTransferReleasesHold(t *testing.T) {
	f := newTreasuryFixture(t, 5)
	transfer := initiateFor(t, f, outboundRequest("trf-1", "500.00", "0xmerchant"))
	f.simulator.FailTransfer(transfer.ProviderReference, "insufficient gas")
	refreshed, err := f.service.Refresh(context.Background(), transfer.ID)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if refreshed.Status != stablecoin.StatusFailed {
		t.Fatalf("status = %s, want FAILED", refreshed.Status)
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.treasury.ID)
	if err != nil {
		t.Fatalf("available: %v", err)
	}
	if !available.Equal(dec("10000.00")) {
		t.Fatalf("available = %s, want 10000 — hold released on failure", available)
	}
}

func TestInboundTransferCreditsOnConfirmation(t *testing.T) {
	f := newTreasuryFixture(t, 1)
	destination := createInboundAccount(t, f)
	request := stablecoin.InitiateRequest{
		IdempotencyKey:     "trf-in-1",
		Direction:          stablecoin.DirectionInbound,
		AssetCode:          "USDC",
		Chain:              "ethereum",
		Network:            "sepolia",
		Amount:             dec("250.00"),
		SourceAddress:      "0xcustomer",
		DestinationAddress: "0xtreasury",
		LedgerAccountID:    destination.ID,
	}
	transfer, err := f.service.Initiate(context.Background(), request)
	if err != nil {
		t.Fatalf("initiate inbound: %v", err)
	}
	refreshed, err := f.service.Refresh(context.Background(), transfer.ID)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if refreshed.Status != stablecoin.StatusConfirmed {
		t.Fatalf("status = %s, want CONFIRMED", refreshed.Status)
	}
	balance, err := f.ledger.Balance(context.Background(), destination.ID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if !balance.Equal(dec("250.00")) {
		t.Fatalf("inbound credit = %s, want 250", balance)
	}
}

func createInboundAccount(t *testing.T, f treasuryFixture) ledger.Account {
	t.Helper()
	account, err := f.ledger.CreateAccount(context.Background(), ledger.Account{Class: ledger.AccountClassLiability, NormalBalance: ledger.NormalBalanceCredit, AssetCode: "USDC"})
	if err != nil {
		t.Fatalf("create inbound account: %v", err)
	}
	return account
}

func TestTransferIdempotencyAndConflict(t *testing.T) {
	f := newTreasuryFixture(t, 1)
	request := outboundRequest("trf-1", "500.00", "0xmerchant")
	first := initiateFor(t, f, request)
	second := initiateFor(t, f, request)
	if second.ID != first.ID {
		t.Fatal("expected replay to return original transfer")
	}
	conflicting := outboundRequest("trf-1", "600.00", "0xmerchant")
	conflicting.LedgerAccountID = f.treasury.ID
	if _, err := f.service.Initiate(context.Background(), conflicting); !errors.Is(err, stablecoin.ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want conflict", err)
	}
}

func TestStateMachineRejectsInvalidTransitions(t *testing.T) {
	if err := stablecoin.ValidateTransition(stablecoin.StatusQuoted, stablecoin.StatusConfirmed); !errors.Is(err, stablecoin.ErrInvalidTransition) {
		t.Fatalf("err = %v, want invalid transition", err)
	}
	if err := stablecoin.ValidateTransition(stablecoin.StatusConfirming, stablecoin.StatusConfirmed); err != nil {
		t.Fatalf("valid transition rejected: %v", err)
	}
}

func TestCallbackHmacVerification(t *testing.T) {
	payload := `{"reference":"TRF-1","confirmations":3}`
	signature := stablecoin.SignCallback("webhook-secret", payload)
	if !stablecoin.VerifyCallback("webhook-secret", payload, signature) {
		t.Fatal("valid signature rejected")
	}
	if stablecoin.VerifyCallback("webhook-secret", payload+"tampered", signature) {
		t.Fatal("tampered payload accepted")
	}
	if stablecoin.VerifyCallback("wrong-secret", payload, signature) {
		t.Fatal("wrong secret accepted")
	}
}
